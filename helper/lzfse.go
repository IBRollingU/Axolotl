package main

// A small reader for LZFSE, the compression Apple uses for pictures inside apps. Everything it reads comes from
// files people add, so every length is checked and the size of the result is known before it starts.

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

var errLZFSE = errors.New("not readable LZFSE data")

func unlzfse(in []byte, limit int) (out []byte, err error) {
	defer func() { // a damaged file can point anywhere, and that only means there's no icon
		if recover() != nil {
			out, err = nil, errLZFSE
		}
	}()
	for {
		if len(in) < 4 {
			return nil, errLZFSE
		}
		switch string(in[:4]) {
		case "bvx$":
			return out, nil
		case "bvx-":
			n := int(binary.LittleEndian.Uint32(in[4:]))
			out, in = append(out, in[8:8+n]...), in[8+n:]
		case "bvxn":
			n, size := int(binary.LittleEndian.Uint32(in[4:])), int(binary.LittleEndian.Uint32(in[8:]))
			if n > limit-len(out) {
				return nil, errLZFSE
			}
			if out, err = lzvn(in[12:12+size], out, len(out)+n); err != nil {
				return nil, err
			}
			in = in[12+size:]
		case "bvx2":
			n := int(binary.LittleEndian.Uint32(in[4:]))
			if n > limit-len(out) {
				return nil, errLZFSE
			}
			used := 0
			if out, used, err = lzfseBlock(in, out, len(out)+n); err != nil {
				return nil, err
			}
			in = in[used:]
		default:
			return nil, errLZFSE
		}
		if len(out) > limit {
			return nil, errLZFSE
		}
	}
}

// again copies n bytes from d bytes back, which may overlap what it writes.
func again(out []byte, n, d, want int) ([]byte, error) {
	if d < 1 || d > len(out) || n > want-len(out) {
		return nil, errLZFSE
	}
	for ; n > 0; n-- {
		out = append(out, out[len(out)-d])
	}
	return out, nil
}

func lzvn(in, out []byte, want int) ([]byte, error) {
	d := 0
	for len(out) < want {
		op := int(in[0])
		l, m, used := 0, 0, 1
		switch {
		case op == 0x06:
			return nil, errLZFSE // it ended early
		case op == 0x0e || op == 0x16:
			in = in[1:]
			continue
		case op >= 0xf0:
			if m = op & 15; m == 0 {
				m, used = int(in[1])+16, 2
			}
		case op >= 0xe0:
			if l = op & 15; l == 0 {
				l, used = int(in[1])+16, 2
			}
		case op >= 0xa0 && op < 0xc0:
			x := int(binary.LittleEndian.Uint16(in[1:]))
			l, m, d, used = op>>3&3, (op&7<<2|x&3)+3, x>>2, 3
		case op >= 0x70 && op < 0x80, op >= 0xd0, op&7 == 6 && op < 0x40:
			return nil, errLZFSE
		default:
			l, m = op>>6, op>>3&7+3
			switch op & 7 {
			case 6: // the same distance as last time
			case 7:
				d, used = int(binary.LittleEndian.Uint16(in[1:])), 3
			default:
				d, used = op&7<<8|int(in[1]), 2
			}
		}
		if l > want-len(out) {
			return nil, errLZFSE
		}
		out, in = append(out, in[used:used+l]...), in[used+l:]
		if m > 0 {
			var err error
			if out, err = again(out, m, d, want); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// backBits reads bits from the end of a buffer towards its start.
type backBits struct {
	b   []byte
	pos int
}

func (r *backBits) take(n int) int {
	r.pos -= n
	if r.pos < 0 {
		panic(errLZFSE)
	}
	v := uint64(0)
	for i, at := 0, r.pos>>3; i < 5 && at+i < len(r.b); i++ {
		v |= uint64(r.b[at+i]) << (8 * i)
	}
	return int(v >> (r.pos & 7) & (1<<n - 1))
}

type fseState struct{ bits, next, symbol int }

func fseTable(freq []int, states int) []fseState {
	t := make([]fseState, 0, states)
	for s, f := range freq {
		if f == 0 {
			continue
		}
		k := bits.LeadingZeros32(uint32(f)) - bits.LeadingZeros32(uint32(states))
		j0 := 2*states>>k - f
		for j := 0; j < f; j++ {
			if j < j0 {
				t = append(t, fseState{k, (f+j)<<k - states, s})
			} else {
				t = append(t, fseState{k - 1, (j - j0) << (k - 1), s})
			}
		}
	}
	return t
}

// values says how each length or distance symbol is spelled: a starting value, plus this many extra bits.
func values(extra []int) (base []int) {
	at := 0
	for _, x := range extra {
		base = append(base, at)
		at += 1 << x
	}
	return
}

var (
	lExtra = []int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 3, 5, 8}
	mExtra = []int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 5, 8, 11}
	dExtra = func() (x []int) {
		for i := 0; i < 64; i++ {
			x = append(x, i/4)
		}
		return
	}()
	lBase, mBase, dBase = values(lExtra), values(mExtra), values(dExtra)
	freqBits            = [16]int{2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14}
	freqValue           = [32]int{0, 2, 1, 4, 0, 3, 1, 0, 0, 2, 1, 5, 0, 3, 1, 0, 0, 2, 1, 6, 0, 3, 1, 0, 0, 2, 1, 7, 0, 3, 1, 0}
)

func lzfseBlock(in, out []byte, want int) ([]byte, int, error) {
	f := [3]uint64{binary.LittleEndian.Uint64(in[8:]), binary.LittleEndian.Uint64(in[16:]), binary.LittleEndian.Uint64(in[24:])}
	field := func(w, at, n int) int { return int(f[w] >> at & (1<<n - 1)) }
	literals, litSize, matches, litBits := field(0, 0, 20), field(0, 20, 20), field(0, 40, 20), field(0, 60, 3)-7
	lmdSize, lmdBits, head := field(1, 40, 20), field(1, 60, 3)-7, field(2, 0, 32)
	if literals > 40000 || matches > 10000 || head < 32 || head > len(in) {
		return nil, 0, errLZFSE
	}
	freq, acc, have, at := make([]int, 20+20+64+256), uint32(0), 0, 32
	for i := range freq {
		for have < 14 && at < head {
			acc |= uint32(in[at]) << have
			have, at = have+8, at+1
		}
		n := freqBits[acc&15]
		switch n {
		case 8:
			freq[i] = 8 + int(acc>>4&15)
		case 14:
			freq[i] = 24 + int(acc>>4&0x3ff)
		default:
			freq[i] = freqValue[acc&31]
		}
		if have -= n; have < 0 {
			return nil, 0, errLZFSE
		}
		acc >>= n
	}
	lt, mt, dt, ct := fseTable(freq[:20], 64), fseTable(freq[20:40], 64), fseTable(freq[40:104], 256), fseTable(freq[104:], 1024)
	if len(lt) > 64 || len(mt) > 64 || len(dt) > 256 || len(ct) > 1024 {
		return nil, 0, errLZFSE
	}
	pay := in[head : head+litSize]
	r, state, lit := backBits{pay, litSize*8 + litBits}, [4]int{}, make([]byte, literals)
	for i := range state {
		state[i] = field(1, 10*i, 10)
	}
	for i := range lit {
		e := ct[state[i&3]]
		state[i&3] = e.next + r.take(e.bits)
		lit[i] = byte(e.symbol)
	}
	pay = in[head+litSize : head+litSize+lmdSize]
	r = backBits{pay, lmdSize*8 + lmdBits}
	next := func(t []fseState, s *int, extra, base []int) int {
		e := t[*s]
		*s = e.next + r.take(e.bits)
		return base[e.symbol] + r.take(extra[e.symbol])
	}
	ls, ms, ds, d := field(2, 32, 10), field(2, 42, 10), field(2, 52, 10), 0
	for ; matches > 0; matches-- {
		l, m := next(lt, &ls, lExtra, lBase), next(mt, &ms, mExtra, mBase)
		if x := next(dt, &ds, dExtra, dBase); x != 0 {
			d = x
		}
		if l > want-len(out) {
			return nil, 0, errLZFSE
		}
		out, lit = append(out, lit[:l]...), lit[l:]
		if m > 0 {
			var err error
			if out, err = again(out, m, d, want); err != nil {
				return nil, 0, err
			}
		}
	}
	if len(out) != want {
		return nil, 0, errLZFSE
	}
	return out, head + litSize + lmdSize, nil
}
