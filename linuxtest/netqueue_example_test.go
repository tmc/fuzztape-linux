package linuxtest_test

import (
	"context"
	"fmt"
	"log"
	"net"

	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func ExampleNetQueue() {
	var network linux.Network
	q := linuxtest.NewNetQueue(&network)
	// Simulate a guest sending a message that the test will drop.
	d := linux.NetworkDial{From: "client", To: "server", Network: "tcp"}
	dial := func(context.Context) (net.Conn, error) {
		return nil, fmt.Errorf("server unavailable")
	}
	c, err := q.Intercept(context.Background(), d, dial)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := c.Write([]byte("ping")); err != nil {
		log.Fatal(err)
	}
	if err := c.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s\n", q.Messages()[0].Payload)
	if err := q.Drop(0); err != nil {
		log.Fatal(err)
	}
	fmt.Println(q.Len())
	// Output:
	// ping
	// 0
}
