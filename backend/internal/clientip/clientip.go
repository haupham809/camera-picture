// Package clientip chuẩn hoá địa chỉ người gọi để đếm lượt thử.
package clientip

import "net/netip"

// Bucket trả về chuỗi đại diện cho MỘT thuê bao.
//
// IPv6 gộp theo /64 vì một thuê bao được cấp cả dải đó; đếm từng địa chỉ thì họ có
// 2^64 lượt thử. Chuỗi không phải địa chỉ được giữ nguyên.
func Bucket(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}
