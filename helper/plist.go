package main

// A small reader for Apple property lists (binary and XML). Only what Axolotl needs:
// an app's Info.plist and the details inside a provisioning profile.

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

var errPlist = errors.New("not a readable property list")

func parsePlist(b []byte) (m map[string]any, err error) {
	defer func() { // a damaged file must never take Axolotl down
		if recover() != nil {
			m, err = nil, errPlist
		}
	}()
	var v any
	if bytes.HasPrefix(b, []byte("bplist00")) {
		v, err = parseBinaryPlist(b)
	} else {
		v, err = parseXMLPlist(b)
	}
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errPlist
	}
	return m, nil
}

type bplist struct {
	b       []byte
	offs    []uint64
	refSize int
	depth   int
	seen    int
}

func beUint(b []byte) (n uint64) {
	for _, c := range b {
		n = n<<8 | uint64(c)
	}
	return
}

func parseBinaryPlist(b []byte) (any, error) {
	if len(b) < 40 {
		return nil, errPlist
	}
	t := b[len(b)-32:]
	offSize, refSize := int(t[6]), int(t[7])
	n, top, table := beUint(t[8:16]), beUint(t[16:24]), beUint(t[24:32])
	if offSize == 0 || offSize > 8 || refSize == 0 || refSize > 8 || n == 0 || n > uint64(len(b)) || table >= uint64(len(b)) || top >= n {
		return nil, errPlist
	}
	p := &bplist{b: b, refSize: refSize, offs: make([]uint64, n)}
	for i := range p.offs {
		s := int(table) + i*offSize
		p.offs[i] = beUint(b[s : s+offSize])
	}
	return p.obj(top)
}

func (p *bplist) obj(i uint64) (any, error) {
	p.depth++
	p.seen++
	defer func() { p.depth-- }()
	if p.depth > 64 || p.seen > 200000 {
		return nil, errPlist
	}
	at := int(p.offs[i])
	kind, low := p.b[at]>>4, int(p.b[at]&15)
	at++
	if kind >= 4 && low == 15 { // the real length follows
		w := 1 << (p.b[at] & 15)
		low = int(beUint(p.b[at+1 : at+1+w]))
		at += 1 + w
	}
	switch kind {
	case 0:
		return low == 9, nil
	case 1:
		return int64(beUint(p.b[at : at+(1<<low)])), nil
	case 3:
		return nil, nil
	case 4:
		return p.b[at : at+low], nil
	case 5:
		return string(p.b[at : at+low]), nil
	case 6:
		u := make([]uint16, low)
		for k := range u {
			u[k] = binary.BigEndian.Uint16(p.b[at+2*k:])
		}
		return string(utf16.Decode(u)), nil
	case 10, 12:
		out := make([]any, 0, min(low, 1024))
		for k := 0; k < low; k++ {
			v, err := p.obj(beUint(p.b[at+k*p.refSize : at+(k+1)*p.refSize]))
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 13:
		out := map[string]any{}
		for k := 0; k < low; k++ {
			key, err := p.obj(beUint(p.b[at+k*p.refSize : at+(k+1)*p.refSize]))
			if err != nil {
				return nil, err
			}
			s := at + (low+k)*p.refSize
			v, err := p.obj(beUint(p.b[s : s+p.refSize]))
			if err != nil {
				return nil, err
			}
			if ks, ok := key.(string); ok {
				out[ks] = v
			}
		}
		return out, nil
	}
	return nil, nil // reals, dates and UIDs aren't needed
}

func parseXMLPlist(b []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		t, err := d.Token()
		if err != nil {
			return nil, errPlist
		}
		if s, ok := t.(xml.StartElement); ok && s.Name.Local != "plist" {
			return xmlValue(d, s, 0)
		}
	}
}

func xmlValue(d *xml.Decoder, s xml.StartElement, depth int) (any, error) {
	if depth > 64 {
		return nil, errPlist
	}
	if s.Name.Local == "dict" || s.Name.Local == "array" {
		m, list, key := map[string]any{}, []any{}, ""
		for {
			t, err := d.Token()
			if err != nil {
				return nil, errPlist
			}
			switch e := t.(type) {
			case xml.EndElement:
				if s.Name.Local == "dict" {
					return m, nil
				}
				return list, nil
			case xml.StartElement:
				if e.Name.Local == "key" {
					if err := d.DecodeElement(&key, &e); err != nil {
						return nil, errPlist
					}
					continue
				}
				v, err := xmlValue(d, e, depth+1)
				if err != nil {
					return nil, err
				}
				m[key] = v
				list = append(list, v)
			}
		}
	}
	var text string
	if err := d.DecodeElement(&text, &s); err != nil && err != io.EOF {
		return nil, errPlist
	}
	switch s.Name.Local {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "integer":
		n, _ := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		return n, nil
	case "date":
		t, _ := time.Parse(time.RFC3339, strings.TrimSpace(text))
		return t, nil
	}
	return text, nil
}

func pstr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// profileDates reads when a provisioning profile was made and when it runs out.
func profileDates(b []byte) (made, expires time.Time, err error) {
	i, j := bytes.Index(b, []byte("<?xml")), bytes.LastIndex(b, []byte("</plist>"))
	if i < 0 || j < i {
		return made, expires, errPlist
	}
	m, err := parsePlist(b[i : j+8])
	if err != nil {
		return made, expires, err
	}
	made, _ = m["CreationDate"].(time.Time)
	expires, _ = m["ExpirationDate"].(time.Time)
	if expires.IsZero() {
		return made, expires, errPlist
	}
	return made, expires, nil
}
