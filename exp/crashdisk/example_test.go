package crashdisk_test

import (
	"fmt"
	"syscall"

	"github.com/tmc/fuzztape-linux/exp/crashdisk"
)

func Example() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	d.WriteAt([]byte("old"), 0)
	d.Flush()
	d.WriteAt([]byte("new"), 0)
	d.PowerCut(crashdisk.Cut{})
	fmt.Println(string(d.Image()[:3]))
	// Output: old
}

func ExampleNew() {
	image := make([]byte, crashdisk.SectorSize)
	d, _ := crashdisk.New(image)
	image[0] = 1
	fmt.Println(d.Image()[0])
	// Output: 0
}

func ExampleDisk_Device() {
	d, _ := crashdisk.New(make([]byte, 1<<20))
	fmt.Println(d.Device().Size)
	// Output: 1048576
}

func ExampleDisk_WriteAt() {
	d, _ := crashdisk.New(make([]byte, 2*crashdisk.SectorSize))
	d.WriteAt([]byte("ab"), crashdisk.SectorSize-1)
	fmt.Println(d.PowerCut(crashdisk.Cut{}).Pending)
	// Output: 2
}

func ExampleDisk_ReadAt() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	d.WriteAt([]byte("hello"), 3)
	buf := make([]byte, 5)
	d.ReadAt(buf, 3)
	fmt.Println(string(buf))
	// Output: hello
}

func ExampleDisk_Flush() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	d.WriteAt([]byte{7}, 0)
	fmt.Println(d.Image()[0])
	d.Flush()
	fmt.Println(d.Image()[0])
	// Output:
	// 0
	// 7
}

func ExampleDisk_Image() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	snapshot := d.Image()
	d.WriteAt([]byte{1}, 0)
	d.Flush()
	fmt.Println(snapshot[0], d.Image()[0])
	// Output: 0 1
}

func ExampleDisk_Fail() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	d.Fail(syscall.ENOSPC, nil)
	_, err := d.WriteAt([]byte{1}, 0)
	fmt.Println(err == syscall.ENOSPC)
	// Output: true
}

func ExampleDisk_PowerCut() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	d.WriteAt([]byte("abcd"), 0)
	d.WriteAt([]byte("wxyz"), 0)
	r := d.PowerCut(crashdisk.Cut{Keep: 1, Tear: 2})
	fmt.Println(r.Pending, string(d.Image()[:4]))
	// Output: 2 wxcd
}

func ExampleDisk_Arm() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	d.Arm(1, crashdisk.Cut{})
	_, err := d.WriteAt([]byte{1}, 0)
	fmt.Println(err == syscall.EIO, d.Flush() == syscall.EIO)
	// Output: true true
}

func ExampleDisk_Disarm() {
	d, _ := crashdisk.New(make([]byte, crashdisk.SectorSize))
	d.Arm(1, crashdisk.Cut{})
	d.WriteAt([]byte{1}, 0)
	r, fired := d.Disarm()
	fmt.Println(r.Pending, fired, d.Flush())
	// Output: 1 true <nil>
}
