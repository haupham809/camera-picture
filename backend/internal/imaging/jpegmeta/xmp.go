package jpegmeta

import (
	"fmt"
	"strings"
)

// xmpNamespace là header chuẩn của APP1 XMP (kết thúc bằng NUL).
const xmpNamespace = "http://ns.adobe.com/xap/1.0/\x00"

func buildXMPSegment(m Metadata) ([]byte, error) {
	packet := buildXMPPacket(m)
	if len(packet) > maxXMPPacketBytes {
		return nil, fmt.Errorf("%w (XMP %d byte, tối đa %d)", ErrTooLarge, len(packet), maxXMPPacketBytes)
	}
	payload := make([]byte, 0, len(xmpNamespace)+len(packet))
	payload = append(payload, xmpNamespace...)
	payload = append(payload, packet...)
	return segment(0xE1, payload)
}

// buildXMPPacket dựng gói XMP theo khuôn RDF/XML chuẩn. Bản TypeScript ở
// mobile/src/export/jpegMeta.ts sinh ra đúng từng byte như hàm này.
func buildXMPPacket(m Metadata) []byte {
	var b strings.Builder
	b.Grow(1024)
	b.WriteString("<?xpacket begin=\"\xEF\xBB\xBF\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n")
	b.WriteString("<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">\n")
	b.WriteString("<rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\">\n")
	b.WriteString("<rdf:Description rdf:about=\"\"")
	b.WriteString(" xmlns:dc=\"http://purl.org/dc/elements/1.1/\"")
	b.WriteString(" xmlns:photoshop=\"http://ns.adobe.com/photoshop/1.0/\"")
	b.WriteString(" xmlns:xmpRights=\"http://ns.adobe.com/xap/1.0/rights/\"")
	if m.Email != "" || m.Website != "" {
		b.WriteString(" xmlns:Iptc4xmpCore=\"http://iptc.org/std/Iptc4xmpCore/1.0/xmlns/\"")
	}
	b.WriteString(">\n")

	if m.Creator != "" {
		fmt.Fprintf(&b, "<dc:creator><rdf:Seq><rdf:li>%s</rdf:li></rdf:Seq></dc:creator>\n", xmlEscape(m.Creator))
	}
	if m.Copyright != "" {
		fmt.Fprintf(&b, "<dc:rights><rdf:Alt><rdf:li xml:lang=\"x-default\">%s</rdf:li></rdf:Alt></dc:rights>\n", xmlEscape(m.Copyright))
	}
	if m.Caption != "" {
		fmt.Fprintf(&b, "<dc:description><rdf:Alt><rdf:li xml:lang=\"x-default\">%s</rdf:li></rdf:Alt></dc:description>\n", xmlEscape(m.Caption))
	}
	if m.Credit != "" {
		fmt.Fprintf(&b, "<photoshop:Credit>%s</photoshop:Credit>\n", xmlEscape(m.Credit))
	}
	if m.UsageTerms != "" {
		fmt.Fprintf(&b, "<xmpRights:UsageTerms><rdf:Alt><rdf:li xml:lang=\"x-default\">%s</rdf:li></rdf:Alt></xmpRights:UsageTerms>\n", xmlEscape(m.UsageTerms))
	}
	if m.LicenseURL != "" {
		fmt.Fprintf(&b, "<xmpRights:WebStatement>%s</xmpRights:WebStatement>\n", xmlEscape(m.LicenseURL))
	}
	if m.Email != "" || m.Website != "" {
		b.WriteString("<Iptc4xmpCore:CreatorContactInfo rdf:parseType=\"Resource\">\n")
		if m.Email != "" {
			fmt.Fprintf(&b, "<Iptc4xmpCore:CiEmailWork>%s</Iptc4xmpCore:CiEmailWork>\n", xmlEscape(m.Email))
		}
		if m.Website != "" {
			fmt.Fprintf(&b, "<Iptc4xmpCore:CiUrlWork>%s</Iptc4xmpCore:CiUrlWork>\n", xmlEscape(m.Website))
		}
		b.WriteString("</Iptc4xmpCore:CreatorContactInfo>\n")
	}

	b.WriteString("</rdf:Description>\n")
	b.WriteString("</rdf:RDF>\n")
	b.WriteString("</x:xmpmeta>\n")
	b.WriteString("<?xpacket end=\"w\"?>")
	return []byte(b.String())
}
