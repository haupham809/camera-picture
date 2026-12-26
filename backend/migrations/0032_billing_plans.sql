-- Thứ tự của các lần store báo về cùng một thuê bao.
--
-- Một thuê bao (transaction_id = originalTransactionId) có nhiều kỳ, mỗi kỳ là một
-- giao dịch riêng, và thông báo của store tới trễ, lặp hoặc đảo thứ tự. Không có hai
-- mốc này thì bản ký cũ gửi lại sẽ ghi đè bản mới: người đã hoàn tiền phát lại hoá đơn
-- lưu từ trước là có lại dung lượng.
--
-- Mặc định 'epoch' để dòng có sẵn nhường cho bất kỳ bản nào tới sau.
ALTER TABLE entitlements
    ADD COLUMN purchased_at     timestamptz NOT NULL DEFAULT 'epoch',
    ADD COLUMN signed_at        timestamptz NOT NULL DEFAULT 'epoch',
    -- Ân hạn khi trừ tiền gia hạn bị lỗi. Tách khỏi expires_at vì bản giao dịch mà
    -- app gửi lên không có thông tin này và sẽ xoá mất nó.
    ADD COLUMN grace_expires_at timestamptz;
