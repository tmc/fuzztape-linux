package scripts_test

import (
	"go/constant"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// Compare the public API of the selected guest with its aliases.
// Loading all six packages with one importer preserves named type identity.
func TestGuestAliases(t *testing.T) {
	const root = "github.com/tmc/go-linux"
	const shim = root + "/fuzztapelinux"
	args := []string{"list", "-deps", "-export", "-f", "{{.ImportPath}} {{.Export}}", shim, shim + "/net", shim + "/oci"}
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	for line := range strings.Lines(string(out)) {
		path, file, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		files[path] = file
	}
	imp := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(files[path])
	})
	load := func(path string) *types.Scope {
		pkg, err := imp.Import(path)
		if err != nil {
			t.Fatalf("import %s: %v", path, err)
		}
		return pkg.Scope()
	}
	for _, suffix := range []string{"", "/net", "/oci"} {
		base, aliases := load(root+suffix), load(shim+suffix)
		for _, name := range base.Names() {
			if !token.IsExported(name) {
				continue
			}
			want, got := base.Lookup(name), aliases.Lookup(name)
			if got == nil {
				t.Errorf("%s%s lacks %s", shim, suffix, name)
				continue
			}
			if reflect.TypeOf(got) != reflect.TypeOf(want) || !types.Identical(got.Type(), want.Type()) {
				t.Errorf("%s: got %s, want %s", shim+suffix, got, want)
				continue
			}
			if c, ok := want.(*types.Const); ok && !constant.Compare(got.(*types.Const).Val(), token.EQL, c.Val()) {
				t.Errorf("%s%s.%s differs from %s", shim, suffix, name, c)
			}
		}
	}
}
