// Package cluster restores networked Linux machines for a single test case.
//
// Boot each fixture with a [linux.NetworkConfig] that joins a network.
// [Restore] joins the restored machines to a fresh, private network. A
// fixture may supply more than one machine. Close the cluster before
// closing its fixtures.
//
// For one-way protocols, set [Node.Queue] on the sender. Use the resulting
// [Cluster.Queue] to inspect, drop or deliver messages in any order. Each
// connection carries one message and the sender sees EOF instead of a reply.
// Use ordinary connections for interactive protocols.
package cluster
