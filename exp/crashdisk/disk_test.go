package crashdisk

import (
	"bytes"
	"math"
	"syscall"
	"testing"
)

func TestCut(t *testing.T) {
	for _, tt := range []struct {
		name string
		cut  Cut
		want string
	}{
		{"drop", Cut{}, "abcd"},
		{"prefix", Cut{Keep: 1}, "wxyz"},
		{"tear", Cut{Keep: 1, Tear: 1}, "w1yz"},
		{"all", Cut{Keep: 3, Tear: 1}, "w12z"},
		{"clamp", Cut{Keep: -1, Tear: 9}, "wxyz"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, _ := New(make([]byte, SectorSize))
			d.WriteAt([]byte("abcd"), 0)
			if err := d.Flush(); err != nil {
				t.Fatal(err)
			}
			p := []byte("wxyz")
			d.WriteAt(p, 0)
			p[0] = '!'
			d.WriteAt([]byte("12"), 1)
			d.Fail(syscall.ENOSPC, syscall.EIO)
			if _, err := d.WriteAt([]byte("!"), 0); err != syscall.ENOSPC {
				t.Fatalf("write = %v", err)
			}
			if err := d.Flush(); err != syscall.EIO {
				t.Fatalf("flush = %v", err)
			}
			d.Fail(nil, nil)
			if got := d.PowerCut(tt.cut); got.Pending != 2 {
				t.Fatalf("cut = %+v", got)
			}
			b := make([]byte, 4)
			if _, err := d.ReadAt(b, 0); err != nil || string(b) != tt.want {
				t.Fatalf("live = %q, %v, want %q", b, err, tt.want)
			}
			if got := d.PowerCut(Cut{}); got != (Result{}) {
				t.Fatalf("second cut = %+v", got)
			}
			if got := string(d.Image()[:4]); got != tt.want {
				t.Fatalf("durable = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShuffle(t *testing.T) {
	run := func(seed uint64) []byte {
		d, _ := New(make([]byte, 4*SectorSize))
		d.WriteAt(bytes.Repeat([]byte{1}, 4*SectorSize), 0)
		r := d.PowerCut(Cut{Keep: 1, Tear: 9, Reorder: true, Seed: seed})
		if r != (Result{Pending: 4, Kept: 1, Bytes: 9}) {
			t.Fatalf("cut = %+v", r)
		}
		image := d.Image()
		if n := bytes.Count(image, []byte{1}); n != SectorSize+9 {
			t.Fatalf("retained %d bytes", n)
		}
		return image
	}
	first := run(0)
	var changed bool
	for seed := range uint64(16) {
		a := run(seed)
		if !bytes.Equal(a, run(seed)) {
			t.Fatalf("seed %d did not replay", seed)
		}
		changed = changed || !bytes.Equal(a, first)
	}
	if !changed {
		t.Fatal("seed had no effect")
	}
}

func TestInterruptedRecovery(t *testing.T) {
	d, _ := New(make([]byte, 3*SectorSize))
	if d.Arm(0, Cut{}) == nil {
		t.Fatal("accepted zero count")
	}
	if err := d.Arm(3, Cut{Keep: 1, Tear: 2}); err != nil {
		t.Fatal(err)
	}
	if d.Arm(1, Cut{}) == nil {
		t.Fatal("replaced scheduled cut")
	}
	d.WriteAt([]byte{8}, 0)
	if err := d.Flush(); err != nil {
		t.Fatal(err)
	}
	n, err := d.WriteAt(bytes.Repeat([]byte{1}, 2*SectorSize), SectorSize-1)
	if n != 1 || err != syscall.EIO {
		t.Fatalf("interrupted write = %d, %v", n, err)
	}
	if _, err := d.WriteAt([]byte{3}, 0); err != syscall.EIO {
		t.Fatalf("write after cut = %v", err)
	}
	if err := d.Flush(); err != syscall.EIO {
		t.Fatalf("flush after cut = %v", err)
	}
	r, ok := d.Disarm()
	if !ok || r != (Result{Pending: 2, Kept: 1, Bytes: 2}) {
		t.Fatalf("cut = %+v, %t", r, ok)
	}
	want := make([]byte, 3*SectorSize)
	want[0] = 8
	copy(want[SectorSize-1:], []byte{1, 1, 1})
	if !bytes.Equal(d.Image(), want) {
		t.Fatal("wrong image after interrupt")
	}
	if _, ok := d.Disarm(); ok {
		t.Fatal("reported same cut twice")
	}
	if _, err := d.WriteAt([]byte{1}, 0); err != nil {
		t.Fatal(err)
	}
	d.PowerCut(Cut{})
	if !bytes.Equal(d.Image(), want) {
		t.Fatal("second cut lost durable data")
	}
}

func TestBounds(t *testing.T) {
	for _, n := range []int{0, 1, SectorSize + 1} {
		if _, err := New(make([]byte, n)); err == nil {
			t.Errorf("accepted image length %d", n)
		}
	}
	d, _ := New(make([]byte, SectorSize))
	for _, off := range []int64{-1, SectorSize - 1, math.MaxInt64} {
		if _, err := d.WriteAt([]byte("ab"), off); err != syscall.EIO {
			t.Errorf("write at %d = %v", off, err)
		}
		if _, err := d.ReadAt(make([]byte, 2), off); err != syscall.EIO {
			t.Errorf("read at %d = %v", off, err)
		}
	}
	if _, err := d.WriteAt(nil, SectorSize); err != nil {
		t.Fatal(err)
	}
	if r := d.PowerCut(Cut{}); r.Pending != 0 {
		t.Errorf("pending = %d", r.Pending)
	}
}
