package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// carPicture makes the part of an Assets.car that holds one flat icon, a single colour, in strips.
func carPicture(name string, w, h int, c [4]byte) []byte {
	le := binary.LittleEndian
	var body []byte
	for y := 0; y < h; y += 100 {
		rows := min(100, h-y)
		raw := bytes.Repeat(c[:], w*rows)
		z := append([]byte("bvx-"), le.AppendUint32(nil, uint32(len(raw)))...)
		z = append(append(z, raw...), "bvx$"...)
		k := append([]byte("KCBC"), make([]byte, 8)...)
		k = le.AppendUint32(le.AppendUint32(k, uint32(rows)), uint32(len(z)))
		body = append(append(body, k...), z...)
	}
	data := append([]byte("MLEC"), 3, 0, 0, 0, 4, 0, 0, 0, 9, 0, 0, 0)
	data = append(data, body...)
	head := make([]byte, 184)
	copy(head, "ISTC")
	le.PutUint32(head[12:], uint32(w))
	le.PutUint32(head[16:], uint32(h))
	copy(head[24:], "BGRA")
	copy(head[40:], name)
	le.PutUint32(head[180:], uint32(len(data)))
	return append(head, data...)
}

func TestAppleTVIcon(t *testing.T) {
	setup(t)
	blue, red := [4]byte{200, 10, 20, 255}, [4]byte{1, 2, 250, 255}
	car := append([]byte("BOMStore junk"), carPicture("ZZZZFlattenedImage-1", 400, 240, red)...)
	car = append(car, carPicture("icon-back.png", 800, 480, red)...)
	car = append(car, carPicture("ZZZZFlattenedImage-2", 800, 480, blue)...)
	m := flatIcon(car)
	if m == nil || m.Bounds().Dx() != 800 {
		t.Fatal("it should take the 800 by 480 flat icon")
	}
	if r, g, b, _ := m.At(799, 479).RGBA(); r>>8 != 20 || g>>8 != 10 || b>>8 != 200 {
		t.Fatalf("wrong colour: %d %d %d", r>>8, g>>8, b>>8)
	}
	for i := 0; i < len(car); i += 40009 { // damaged and cut-off files must never stop Axolotl
		flatIcon(car[:i])
		c := bytes.Clone(car)
		for j := i; j < min(i+5, len(c)); j++ {
			c[j] ^= 0xff
		}
		flatIcon(c)
	}

	f := newFile()
	o, _ := os.Create(f)
	z := zip.NewWriter(o)
	w, _ := z.Create("Payload/A.app/Assets.car")
	w.Write(car)
	z.Close()
	o.Close()
	store.edit(func(d *Data) { d.Apps = append(d.Apps, &App{ID: "old", Name: "Old", File: f}) })
	missedIcons()
	if _, err := os.Stat(iconFile("old")); err != nil {
		t.Fatal("an app that was already there should get its icon")
	}
	os.Remove(iconFile("old"))
	missedIcons()
	if _, err := os.Stat(iconFile("old")); err == nil {
		t.Fatal("it only needs to look once")
	}
}

func FuzzLZFSE(f *testing.F) {
	f.Add([]byte("bvx-\x01\x00\x00\x00abvx$"))
	f.Add([]byte("bvxn\x05\x00\x00\x00\x05\x00\x00\x00\xe1a\xf4\x06\x00bvx$"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if out, err := unlzfse(b, 1<<20); err == nil && len(out) > 1<<20 {
			t.Fatal("more than it was allowed")
		}
	})
}
