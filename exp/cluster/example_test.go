package cluster_test

import (
	"context"
	"fmt"
	"log"

	"github.com/tmc/fuzztape-linux/exp/cluster"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func exampleFixture() *linuxtest.Fixture {
	config := linux.Config{Network: linux.NetworkConfig{Join: new(linux.Network), Name: "base"}}
	f, err := linuxtest.NewFixture(context.Background(), config, nil)
	if err != nil {
		log.Fatal(err)
	}
	return f
}

func Example() {
	f := exampleFixture()
	defer f.Close()
	c, err := cluster.Restore(
		cluster.Node{Name: "db", Fixture: f},
		cluster.Node{Name: "app", Fixture: f},
	)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	fmt.Println(len(c.Machines))
	// Output: 2
}

func ExampleRestore() {
	_, err := cluster.Restore(cluster.Node{Name: "app"})
	fmt.Println(err)
	// Output: cluster: missing name or fixture for "app"
}

func ExampleCluster_SetConnected() {
	f := exampleFixture()
	defer f.Close()
	c, err := cluster.Restore(
		cluster.Node{Name: "db", Fixture: f},
		cluster.Node{Name: "app", Fixture: f, Queue: true},
	)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	result, err := c.Machines["app"].Exec(ctx, "sh", "-c", "echo update | nc -w 2 db 7000")
	if err != nil || result.ExitCode != 0 {
		log.Fatal(result, err)
	}
	fmt.Printf("%s", c.Queue.Messages()[0].Payload)
	if err := c.SetConnected("db", false); err != nil {
		log.Fatal(err)
	}
	_, err = c.Queue.Deliver(ctx, 0)
	fmt.Println("delivery failed:", err != nil)
	// Output:
	// update
	// delivery failed: true
}

func ExampleCluster_Close() {
	f := exampleFixture()
	defer f.Close()
	for range 2 {
		c, err := cluster.Restore(cluster.Node{Name: "db", Fixture: f})
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(c.Queue.Len())
		if err := c.Close(); err != nil {
			log.Fatal(err)
		}
	}
	// Output:
	// 0
	// 0
}
