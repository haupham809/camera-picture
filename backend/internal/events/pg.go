package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// channel dùng chung cho mọi buổi chụp. Mỗi buổi một kênh thì phải LISTEN/UNLISTEN theo
// từng kết nối của app, trên một kết nối cơ sở dữ liệu đang bận chờ.
const channel = "hfoto_events"

// Notify gửi lời nhắc BÊN TRONG giao dịch ghi: Postgres chỉ phát nó khi giao dịch
// commit, nên app không bao giờ kéo về trước khi dữ liệu có mặt, và giao dịch bị huỷ thì
// không nhắc gì.
func Notify(ctx context.Context, tx pgx.Tx, e Event) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, channel, string(raw)); err != nil {
		return fmt.Errorf("gửi lời nhắc: %w", err)
	}
	return nil
}

const (
	// Kết nối đứt mà không có gói RST thì chờ mãi cũng không thấy lỗi; phải tự hỏi thăm.
	pingEvery    = time.Minute
	pingTimeout  = 10 * time.Second
	reconnectMin = time.Second
	reconnectMax = 30 * time.Second
)

// Listen chuyển thông báo của Postgres vào hub cho tới khi ctx bị huỷ.
//
// Dùng một kết nối RIÊNG ngoài pool: nó bận chờ suốt đời tiến trình. Tiến trình tự nghe
// lại cả thông báo của chính mình, nên không có đường phát thứ hai để trôi lệch.
func Listen(ctx context.Context, cfg *pgx.ConnConfig, hub *Hub, log *slog.Logger) {
	wait := reconnectMin
	for ctx.Err() == nil {
		started := time.Now()
		err := listenOnce(ctx, cfg, hub, log)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > reconnectMax {
			wait = reconnectMin
		}
		// Rải ngẫu nhiên để các tiến trình không cùng ập vào Postgres vừa sống lại.
		delay := wait/2 + rand.N(wait/2)
		log.Warn("events: mất kết nối nghe thông báo, sẽ nối lại", "err", err, "delay", delay)
		wait = min(wait*2, reconnectMax)
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
}

func listenOnce(ctx context.Context, cfg *pgx.ConnConfig, hub *Hub, log *slog.Logger) error {
	dialCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(dialCtx, cfg)
	if err != nil {
		return err
	}
	defer func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = conn.Close(c)
	}()
	if _, err := conn.Exec(dialCtx, "LISTEN "+channel); err != nil {
		return err
	}
	// Mọi thứ xảy ra trước dòng này đã lỡ.
	hub.Resync()

	for {
		waitCtx, cancel := context.WithTimeout(ctx, pingEvery)
		n, err := conn.WaitForNotification(waitCtx)
		cancel()
		if n != nil {
			var e Event
			if jsonErr := json.Unmarshal([]byte(n.Payload), &e); jsonErr != nil {
				log.Warn("events: thông báo không đọc được", "err", jsonErr)
			} else {
				hub.Publish(e)
			}
		}
		if err == nil {
			continue
		}
		if ctx.Err() != nil || conn.IsClosed() || !pgconn.Timeout(err) {
			return err
		}
		pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
		err = conn.Ping(pingCtx)
		cancel()
		if err != nil {
			return err
		}
	}
}
