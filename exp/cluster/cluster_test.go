package cluster_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tmc/fuzztape-linux/exp/cluster"
	"github.com/tmc/fuzztape-linux/linuxtest"
	linux "github.com/tmc/go-linux/fuzztapelinux"
)

func TestInvalidNodes(t *testing.T) {
	f := new(linuxtest.Fixture)
	for _, tt := range []struct {
		name  string
		nodes []cluster.Node
	}{
		{"empty", nil},
		{"unnamed", []cluster.Node{{Fixture: f}}},
		{"no fixture", []cluster.Node{{Name: "a"}}},
		{"duplicate", []cluster.Node{{Name: "db", Fixture: f}, {Name: "DB", Fixture: f}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := cluster.Restore(tt.nodes...); err == nil {
				t.Error("Restore succeeded")
			}
		})
	}
}

func TestPartition(t *testing.T) {
	if testing.Short() {
		t.Skip("boots networked guests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cfg := linux.Config{Network: linux.NetworkConfig{Join: new(linux.Network), Name: "base"}}
	f, err := linuxtest.NewFixture(ctx, cfg, func(ctx context.Context, vm *linux.Machine) error {
		cmd := vm.Command("sh", "-c", `nc -lk -p 7000 -e /bin/cat </dev/null >/dev/null 2>&1 &
for i in $(seq 1 100); do
	nc -z 127.0.0.1 7000 2>/dev/null && exit 0
	sleep 0.05
done
exit 1`)
		cmd.User = "root"
		return cmd.Run(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := cluster.Restore(cluster.Node{Name: "server", Fixture: f}, cluster.Node{Name: "client", Fixture: f, Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetConnected("missing", false); err == nil {
		t.Fatal("isolated unknown node")
	}
	send := func(from, to, msg string) linux.Result {
		t.Helper()
		r, err := c.Machines[from].Exec(ctx, "sh", "-c", "echo "+msg+" | nc -w 2 "+to+" 7000")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, msg := range []string{"one", "two", "three", "four"} {
		if r := send("client", "server", msg); r.ExitCode != 0 || r.Stdout != "" {
			t.Fatalf("send %s = %+v", msg, r)
		}
	}
	if c.Queue.Len() != 4 {
		t.Fatal(c.Queue.Messages())
	}
	if err := c.SetConnected("client", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Queue.Deliver(ctx, 0); err == nil || !strings.Contains(err.Error(), "partitioned") {
		t.Fatalf("delivery across partition: %v", err)
	}
	if r := send("server", "client", "blocked"); r.ExitCode == 0 {
		t.Fatalf("unexpected reply: %+v", r)
	}
	if err := c.SetConnected("client", true); err != nil {
		t.Fatal(err)
	}
	if r := send("server", "client", "direct"); r.Stdout != "direct\n" || r.ExitCode != 0 {
		t.Fatalf("direct: %+v", r)
	}
	if err := c.Queue.Drop(1); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"four\n", "two\n"} {
		if got, err := c.Queue.Deliver(ctx, 1-i); err != nil || string(got) != want {
			t.Fatalf("delivery %d = %q, %v, want %q", i, got, err, want)
		}
	}
	if got := c.Queue.Len(); got != 0 {
		t.Fatalf("queue length = %d, want 0", got)
	}
}
