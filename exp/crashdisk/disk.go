package crashdisk

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"sync"
	"syscall"

	linux "github.com/tmc/go-linux/fuzztapelinux"
)

// SectorSize is the guest block device sector size in bytes.
const SectorSize = 512

// A Disk is a memory-backed block device with a volatile write cache.
// Use [New] to create one. Its methods are safe for concurrent use.
type Disk struct {
	mu                 sync.Mutex
	live, durable      []byte
	pending            []write
	writeErr, flushErr error

	remaining int
	cut       Cut
	fired     bool
	result    Result
}

type write struct {
	off  int
	data []byte
}

// New returns a disk initialized with a copy of image.
// Its length must be a positive multiple of [SectorSize].
func New(image []byte) (*Disk, error) {
	if len(image) == 0 || len(image)%SectorSize != 0 {
		return nil, errors.New("crashdisk: image size must be a positive multiple of 512")
	}
	return &Disk{live: bytes.Clone(image), durable: bytes.Clone(image)}, nil
}

// Device returns the entry for linux.Config.Disks.
func (d *Disk) Device() linux.Disk {
	return linux.Disk{Reader: d, Writer: d, Size: int64(len(d.live))}
}

// Image returns a copy of the durable image, excluding pending writes.
func (d *Disk) Image() []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return bytes.Clone(d.durable)
}

// Fail sets the errors returned by WriteAt and Flush. A nil error
// clears the corresponding fault. Failed requests leave the cache intact.
func (d *Disk) Fail(writeErr, flushErr error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writeErr, d.flushErr = writeErr, flushErr
}

// ReadAt reads the live image, including pending writes.
func (d *Disk) ReadAt(p []byte, off int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if off < 0 || off > int64(len(d.live)-len(p)) {
		return 0, syscall.EIO
	}
	return copy(p, d.live[off:]), nil
}

// WriteAt buffers p, splitting it at each sector boundary.
// Each piece counts separately, even for repeated writes to one sector.
// When an armed cut fires, the returned count covers only pieces
// completed before the triggering piece. See [Disk.Image] for durability.
func (d *Disk) WriteAt(p []byte, off int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fired || off < 0 || off > int64(len(d.live)-len(p)) {
		return 0, syscall.EIO
	}
	if d.writeErr != nil {
		return 0, d.writeErr
	}
	p = bytes.Clone(p)
	for n := 0; n < len(p); {
		start := int(off) + n
		end := min(len(p), n+(SectorSize-start%SectorSize))
		copy(d.live[start:], p[n:end])
		d.pending = append(d.pending, write{start, p[n:end]})
		if d.remaining > 0 {
			d.remaining--
			if d.remaining == 0 {
				d.result = d.powerCut(d.cut)
				d.fired = true
				return n, syscall.EIO
			}
		}
		n = end
	}
	return len(p), nil
}

// Flush makes all pending writes durable. The guest block driver
// calls Flush for a REQ_OP_FLUSH barrier.
func (d *Disk) Flush() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fired {
		return syscall.EIO
	}
	if d.flushErr != nil {
		return d.flushErr
	}
	for _, w := range d.pending {
		copy(d.durable[w.off:], w.data)
	}
	d.pending = nil
	return nil
}

// A Cut selects which pending sector writes survive a power loss.
// The zero value loses them all. Counts are clamped to available data.
type Cut struct {
	Keep    int    // number of whole writes to keep
	Tear    int    // additional bytes to keep from the start of the next write
	Reorder bool   // shuffle writes before selecting and applying them
	Seed    uint64 // seed for the shuffle
}

// Result reports the effects of a power cut.
type Result struct {
	Pending int // pending sector writes before the cut
	Kept    int // whole writes retained, excluding the tear
	Bytes   int // bytes retained from the next write
}

// PowerCut applies c and replaces the live image with the resulting
// durable image. It cancels any scheduled cut. A previously triggered
// [Disk.Arm] still requires [Disk.Disarm] before writing again.
func (d *Disk) PowerCut(c Cut) Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.remaining = 0
	return d.powerCut(c)
}

func (d *Disk) powerCut(c Cut) Result {
	p := d.pending
	if c.Reorder {
		r := rand.New(rand.NewPCG(c.Seed, 1))
		r.Shuffle(len(p), func(i, j int) { p[i], p[j] = p[j], p[i] })
	}
	res := Result{Pending: len(p), Kept: min(max(0, c.Keep), len(p))}
	for _, w := range p[:res.Kept] {
		copy(d.durable[w.off:], w.data)
	}
	if res.Kept < len(p) {
		w := p[res.Kept]
		res.Bytes = min(max(0, c.Tear), len(w.data))
		copy(d.durable[w.off:], w.data[:res.Bytes])
	}
	copy(d.live, d.durable)
	d.pending = nil
	return res
}

// Arm schedules c immediately after buffering the nth subsequent sector
// write, counting across flushes. The interrupted write fails with EIO,
// as do subsequent writes and flushes until [Disk.Disarm].
func (d *Disk) Arm(n int, c Cut) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if n < 1 {
		return errors.New("crashdisk: sector count must be positive")
	}
	if d.fired || d.remaining > 0 {
		return errors.New("crashdisk: cut already armed")
	}
	d.remaining, d.cut = n, c
	return nil
}

// Disarm cancels a scheduled cut, allows writes again, and returns
// the result of the cut and whether it fired.
func (d *Disk) Disarm() (Result, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, fired := d.result, d.fired
	d.remaining, d.result, d.fired = 0, Result{}, false
	return res, fired
}
