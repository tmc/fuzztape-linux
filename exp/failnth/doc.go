// Package failnth tests a workload by failing one operation at a time.
// [Sweep] runs the workload afresh for each position, counting calls to
// [Fault.Hit] or changes to a mounted [Fault.FS]. To replay a failure,
// run the same workload with &failnth.Fault{N: failure.N}.
//
// The order of calls must be repeatable for positions to identify the
// same operations across runs. Concurrent calls are counted in the order
// they reach Hit.
package failnth
