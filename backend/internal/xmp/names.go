package xmp

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// duplicateDir chứa sidecar của các ảnh trùng tên.
const duplicateDir = "trung-ten"

// maxNameBytes chừa chỗ cho đuôi file: đa số hệ thống file giới hạn 255 byte mỗi tên.
const maxNameBytes = 200

// sidecarNames chọn đường dẫn trong ZIP cho từng ảnh ĐÃ CHỈNH; ảnh chưa chỉnh là "".
//
// Phần mềm trên máy tính ghép sidecar với ảnh chỉ bằng tên, nên không được đổi tên file
// để tránh trùng. Hai thân máy cùng đếm ra DSC_4001 thì KHÔNG tấm nào nằm ở gốc: đặt
// một tấm ở đó là để điểm của máy này rơi vào ảnh của máy kia mà không ai biết. Ảnh
// chưa chỉnh cũng được tính vì đúng lý do ấy.
func sidecarNames(photos []Photo) []string {
	raws, stems, fulls := map[string]int{}, map[string]int{}, map[string]int{}
	for _, p := range photos {
		stem, ext := splitName(p)
		stems[fold(stem)]++
		fulls[fold(stem+ext)]++
		if p.IsRaw {
			raws[fold(stem)]++
		}
	}

	used := map[string]bool{}
	next := map[string]int{}
	out := make([]string, len(photos))
	for i, p := range photos {
		if !p.Edited {
			continue
		}
		stem, ext := splitName(p)
		name := stem + ".xmp"
		unique := raws[fold(stem)] == 1
		if !p.IsRaw {
			unique = stems[fold(stem)] == 1
			if !unique {
				// Chụp RAW+JPEG: DSC_4001.xmp là của file RAW. Tên kiểu DSC_4001.JPG.xmp
				// là quy ước của darktable và digiKam.
				name = stem + ext + ".xmp"
				unique = fulls[fold(stem+ext)] == 1
			}
		}

		path := name
		if !unique || used[fold(path)] {
			camera := cleanName(p.Camera)
			if camera == "" {
				camera = "khong-ro-may"
			}
			dir := duplicateDir + "/" + camera
			path = dir + "/" + name
			// Nhớ số đã dùng tới đâu, để nghìn ảnh cùng tên không thành triệu lần dò.
			key := fold(path)
			for used[fold(path)] {
				if next[key] == 0 {
					next[key] = 1
				}
				next[key]++
				path = fmt.Sprintf("%s-%d/%s", dir, next[key], name)
			}
		}
		used[fold(path)] = true
		out[i] = path
	}
	return out
}

// fold: ổ đĩa của macOS và Windows không phân biệt hoa thường.
func fold(s string) string { return strings.ToLower(s) }

// splitName tách tên file thành phần tên đã làm sạch và đuôi (kèm dấu chấm).
func splitName(p Photo) (stem, ext string) {
	name := p.Filename
	// Lấy phần cuối, vì có nguồn gửi cả đường dẫn trên thẻ ("100NZ8/DSC_4001.NEF").
	// Đây cũng là thứ chặn "../" ghi ra ngoài thư mục giải nén.
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name, ext = name[:i], name[i:]
	}
	stem = cleanName(name)
	if stem == "" {
		stem = "anh-" + p.ID
	}
	if ext = cleanName(strings.TrimPrefix(ext, ".")); ext != "" {
		ext = "." + ext
	}
	if len(ext) > 16 {
		ext = ""
	}
	return stem, ext
}

// cleanName bỏ những gì không đứng được trong một tên file trên cả ba hệ điều hành.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(s, "_"))
	if len(s) > maxNameBytes {
		cut := maxNameBytes
		for !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return strings.Trim(s, " .")
}
