package main

// App icons. Apple stores them in its own kind of PNG that most browsers can't show, so they're converted.
// Apple TV icons live in a different format, which tvicon.go reads. An app with no readable icon gets a coloured
// tile with its first letter.

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

var iconName = regexp.MustCompile(`^Payload/[^/]+\.app/(?i:[^/]*icon[^/]*)\.png$`)

func iconFile(id string) string { return filepath.Join(home, "icons", filepath.Base(id)+".png") }

func saveIcon(id, ipa string) {
	os.MkdirAll(filepath.Join(home, "icons"), 0o700)
	z, err := zip.OpenReader(ipa)
	if err != nil {
		return
	}
	defer z.Close()
	var best image.Image
	tried := 0
	for _, f := range z.File {
		if !iconName.MatchString(f.Name) || f.UncompressedSize64 > 4<<20 || tried > 40 {
			continue
		}
		tried++
		r, err := f.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(r, 4<<20))
		r.Close()
		if err != nil {
			continue
		}
		if m, err := decodeIcon(b); err == nil && m.Bounds().Dx() == m.Bounds().Dy() && (best == nil || m.Bounds().Dx() > best.Bounds().Dx()) {
			best = m
		}
	}
	if best == nil {
		best = tvIcon(z)
	}
	if best == nil {
		os.Remove(iconFile(id))
		return
	}
	var out bytes.Buffer
	if png.Encode(&out, best) == nil {
		os.WriteFile(iconFile(id), out.Bytes(), 0o600)
	}
}

// missedIcons goes back once for apps added before Axolotl could read Apple TV icons.
func missedIcons() {
	var todo []App
	store.read(func(d *Data) {
		for _, a := range d.Apps {
			if d.Icons < 1 {
				todo = append(todo, *a)
			}
		}
	})
	for _, a := range todo {
		if _, err := os.Stat(iconFile(a.ID)); err != nil && a.File != "" {
			saveIcon(a.ID, a.File)
		}
	}
	store.edit(func(d *Data) { d.Icons = 1 })
}

var errIcon = errors.New("not a readable icon")

func decodeIcon(b []byte) (image.Image, error) {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err == nil && c.Width <= 2048 && c.Height <= 2048 {
		return png.Decode(bytes.NewReader(b))
	}
	if len(b) < 60 || string(b[12:16]) != "CgBI" {
		return nil, errIcon
	}
	var w, h int
	data := []byte{}
	for at := 8; at+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[at:]))
		if n < 0 || at+12+n > len(b) {
			return nil, errIcon
		}
		d := b[at+8 : at+8+n]
		switch string(b[at+4 : at+8]) {
		case "IHDR":
			if n < 13 || d[8] != 8 || d[9] != 6 || d[12] != 0 {
				return nil, errIcon
			}
			w, h = int(binary.BigEndian.Uint32(d)), int(binary.BigEndian.Uint32(d[4:]))
		case "IDAT":
			data = append(data, d...)
		}
		at += 12 + n
	}
	if w < 1 || h < 1 || w > 2048 || h > 2048 {
		return nil, errIcon
	}
	stride := w * 4
	raw := make([]byte, (stride+1)*h)
	if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(data)), raw); err != nil {
		return nil, errIcon
	}
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	prev := make([]byte, stride)
	for y := 0; y < h; y++ {
		kind, row := raw[y*(stride+1)], raw[y*(stride+1)+1:(y+1)*(stride+1)]
		for i := range row {
			var a, c int
			if i >= 4 {
				a, c = int(row[i-4]), int(prev[i-4])
			}
			up := int(prev[i])
			switch kind {
			case 1:
				row[i] += byte(a)
			case 2:
				row[i] += byte(up)
			case 3:
				row[i] += byte((a + up) / 2)
			case 4:
				pa, pb, pc := abs(up-c), abs(a-c), abs(a+up-2*c)
				switch {
				case pa <= pb && pa <= pc:
					row[i] += byte(a)
				case pb <= pc:
					row[i] += byte(up)
				default:
					row[i] += byte(c)
				}
			}
		}
		for x := 0; x < w; x++ { // blue, green, red, with the transparency already multiplied in
			p := row[x*4:]
			al := int(p[3])
			un := func(v byte) uint8 {
				if al == 0 {
					return 0
				}
				return uint8(min(255, int(v)*255/al))
			}
			m.SetNRGBA(x, y, color.NRGBA{un(p[2]), un(p[1]), un(p[0]), p[3]})
		}
		prev = row
	}
	return m, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
