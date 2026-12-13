// Package crashdisk models power loss on a guest block device.
//
// Give [Disk.Device] to linux.Config.Disks. The guest sees its writes
// immediately, but only a successful block flush makes them durable.
// To simulate a crash, close the guest without unmounting, call
// [Disk.PowerCut], and attach the disk to a fresh machine. [Disk.Arm]
// can interrupt a write during recovery.
//
// The model sees only writes that reached the device. It keeps two
// copies of the image plus the writes since the last flush or cut.
package crashdisk
