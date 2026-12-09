package gsum

import (
	"math/rand"
	"testing"
)

func recv(ver byte, vals []uint32) []byte {
	return rec(int(ver), vals)
}

// splitRun feeds data with an arbitrary chunk plan (including empty chunks).
func splitRun(data []byte, plan []int) ([]float64, []ErrCode) {
	p := New()
	out := []float64{}
	prev := 0
	for _, c := range plan {
		if c > len(data) {
			c = len(data)
		}
		if c < prev {
			continue
		}
		v, _ := p.Feed(data[prev:c])
		out = append(out, v...)
		prev = c
	}
	v, _ := p.Feed(data[prev:])
	out = append(out, v...)
	p.Close()
	return out, p.Errors()
}

func TestArbitrarySplitsMalformed(t *testing.T) {
	// corpus mixing valid records with malformed ones.
	rnd := rand.New(rand.NewSource(99))
	data := []byte{}
	for i := 0; i < 30; i++ {
		switch rnd.Intn(6) {
		case 0:
			data = append(data, byte(9)) // bad version
		case 1:
			data = append(data, hdr(2, 300+rnd.Intn(200))...)
			data = append(data, make([]byte, rnd.Intn(50))...)
		case 2:
			r := rec(3, []uint32{uint32(rnd.Intn(1000)), uint32(rnd.Intn(1000))})
			r[len(r)-1] ^= 0x5A
			data = append(data, r...)
		case 3:
			vals := make([]uint32, rnd.Intn(6))
			for j := range vals {
				vals[j] = uint32(rnd.Intn(1000))
			}
			data = append(data, rec(rnd.Intn(2)+1, vals)...)
		default:
			vals := make([]uint32, rnd.Intn(6)+1)
			for j := range vals {
				vals[j] = uint32(rnd.Intn(1000))
			}
			data = append(data, rec(3, vals)...)
		}
	}
	whole, wholeErrs := runAll(data, len(data))
	for s := 0; s < 500; s++ {
		r := rand.New(rand.NewSource(int64(s)))
		plan := make([]int, 0, 40)
		cur := 0
		for cur < len(data) {
			cur += r.Intn(7) // may be zero -> empty chunk
			plan = append(plan, cur)
		}
		got, gotErrs := splitRun(data, plan)
		if !eq(whole, got) || !eqE(wholeErrs, gotErrs) {
			t.Fatalf("split %d mismatch: %v/%v vs %v/%v", s, whole, wholeErrs, got, gotErrs)
		}
	}
}

func TestOneByteAtATime(t *testing.T) {
	whole, ea := runAll(sample, len(sample))
	one, eb := runAll(sample, 1)
	if !eq(whole, one) || !eqE(ea, eb) {
		t.Fatal("one-byte mismatch")
	}
}

func TestBadRecordThenGood(t *testing.T) {
	// bad checksum, bad version, too-long record then valid records.
	data := []byte{}
	b := rec(3, []uint32{5})
	b[len(b)-1] ^= 0x11
	data = append(data, b...)
	data = append(data, byte(7))
	data = append(data, hdr(3, 400)...)
	data = append(data, make([]byte, 400*4+1)...)
	data = append(data, rec(1, []uint32{42})...)
	data = append(data, rec(2, []uint32{7, 8})...)
	got, errs := runAll(data, 3)
	if !eq(got, []float64{42, 15}) {
		t.Fatalf("results after bad records: %v", got)
	}
	if !eqE(errs, []ErrCode{ErrChecksum, ErrVersion, ErrTooLong}) {
		t.Fatalf("errors: %v", errs)
	}
}

func TestCountAtLimit(t *testing.T) {
	vals := make([]uint32, MaxCount)
	for i := range vals {
		vals[i] = uint32(i)
	}
	data := rec(2, vals)
	got, errs := runAll(data, 5)
	if len(errs) != 0 || len(got) != 1 {
		t.Fatalf("limit rejected: %v %v", got, errs)
	}
	over := rec(2, make([]uint32, MaxCount+1))
	for _, c := range []int{1, 2, 3, 7, 4096} {
		_, errs := runAll(over, c)
		if !eqE(errs, []ErrCode{ErrTooLong}) {
			t.Fatalf("over limit chunk %d: %v", c, errs)
		}
	}
}

func TestCloseTwice(t *testing.T) {
	p := New()
	p.Feed(rec(1, []uint32{1}))
	p.Close()
	p.Close()
	if len(p.Errors()) != 0 {
		t.Fatalf("double close: %v", p.Errors())
	}
}
