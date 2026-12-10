package linuxtest

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	linux "github.com/goccy/go-linux"
	"github.com/tmc/fuzztape"
)

// TxtarSpec describes a self-contained failure reproducer in txtar format.
type TxtarSpec struct {
	// Comment is an optional header written above the archive sections.
	Comment string
	// Records is an optional fuzztape op trace, written as comments in the
	// archive header.
	Records []fuzztape.Record
	// FS is the mounted filesystem state to snapshot under files/. May be nil.
	FS *FS
	// Mount is the guest mount path for FS. Defaults to "/data" when empty.
	Mount string
	// Commands are the guest shell commands written to commands.sh.
	Commands []string
	// Expected is the expected combined stdout+stderr output written to
	// expected.txt.
	Expected string
}

const (
	txtarFilesPrefix = "files/"
	txtarCommands    = "commands.sh"
	txtarExpected    = "expected.txt"
	txtarDefaultMnt  = "/data"
)

// ExportTxtar formats spec as a standard txtar archive containing the
// filesystem state under files/, commands.sh, and expected.txt.
//
// Files that are valid UTF-8 text ending in a newline (and free of txtar
// section markers) are stored verbatim; binary files and files without a
// trailing newline (such as a torn WAL) are base64-encoded under a .b64
// suffix so ReplayTxtar restores their exact bytes.
func ExportTxtar(spec TxtarSpec) ([]byte, error) {
	mount := spec.Mount
	if mount == "" {
		mount = txtarDefaultMnt
	}

	var buf bytes.Buffer
	if spec.Comment != "" {
		for line := range strings.SplitSeq(strings.TrimRight(spec.Comment, "\n"), "\n") {
			fmt.Fprintf(&buf, "# %s\n", line)
		}
	}
	fmt.Fprintf(&buf, "# mount: %s\n", mount)
	for i, r := range spec.Records {
		if r.Args != "" {
			fmt.Fprintf(&buf, "# op %d: %s %s\n", i, r.Name, r.Args)
		} else {
			fmt.Fprintf(&buf, "# op %d: %s\n", i, r.Name)
		}
	}

	if spec.FS != nil {
		err := fs.WalkDir(spec.FS, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := spec.FS.ReadFile(p)
			if err != nil {
				return err
			}
			if isPlainTxtarText(data) {
				writeTxtarSection(&buf, txtarFilesPrefix+p, data)
			} else {
				enc := base64.StdEncoding.EncodeToString(data) + "\n"
				writeTxtarSection(&buf, txtarFilesPrefix+p+".b64", []byte(enc))
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("linuxtest: export fs: %w", err)
		}
	}

	cmds := strings.Join(spec.Commands, "\n")
	if cmds != "" && !strings.HasSuffix(cmds, "\n") {
		cmds += "\n"
	}
	writeTxtarSection(&buf, txtarCommands, []byte(cmds))

	exp := spec.Expected
	if exp != "" && !strings.HasSuffix(exp, "\n") {
		exp += "\n"
	}
	writeTxtarSection(&buf, txtarExpected, []byte(exp))

	return buf.Bytes(), nil
}

// ReplayTxtar restores a fresh machine from fix, mounts the archive's
// files/ entries, runs commands.sh in the guest, and verifies that the
// combined output matches expected.txt. It returns nil if the exact
// failure reproduced.
func ReplayTxtar(ctx context.Context, fix *Fixture, config linux.Config, archive []byte) error {
	if fix == nil {
		return errors.New("linuxtest: replay txtar: nil fixture")
	}
	comment, files, err := parseTxtar(archive)
	if err != nil {
		return fmt.Errorf("linuxtest: replay txtar: %w", err)
	}
	cmds, ok := files[txtarCommands]
	if !ok {
		return fmt.Errorf("linuxtest: replay txtar: missing %s", txtarCommands)
	}
	wantBytes, ok := files[txtarExpected]
	if !ok {
		return fmt.Errorf("linuxtest: replay txtar: missing %s", txtarExpected)
	}

	mount := txtarDefaultMnt
	for line := range strings.SplitSeq(comment, "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSpace(line), "# mount:"); ok {
			if m = strings.TrimSpace(m); m != "" {
				mount = m
			}
		}
	}

	fsys := NewFS()
	var fileNames []string
	for name := range files {
		if strings.HasPrefix(name, txtarFilesPrefix) {
			fileNames = append(fileNames, name)
		}
	}
	slices.Sort(fileNames)
	for _, name := range fileNames {
		rel := strings.TrimPrefix(name, txtarFilesPrefix)
		data := files[name]
		if target, ok := strings.CutSuffix(rel, ".b64"); ok {
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
			if err != nil {
				return fmt.Errorf("linuxtest: replay txtar: decode %s: %w", name, err)
			}
			rel = target
			data = decoded
		}
		if err := mkdirAllFS(fsys, path.Dir(rel)); err != nil {
			return fmt.Errorf("linuxtest: replay txtar: mkdir %s: %w", path.Dir(rel), err)
		}
		if err := fsys.WriteFile(rel, data, 0o644); err != nil {
			return fmt.Errorf("linuxtest: replay txtar: write %s: %w", rel, err)
		}
	}

	if len(fileNames) > 0 {
		mounts := append([]linux.Mount(nil), config.Mounts...)
		mounts = append(mounts, linux.Mount{Path: mount, FS: fsys})
		config.Mounts = mounts
	}

	vm, err := fix.Restore(config)
	if err != nil {
		return err
	}
	defer vm.Close()

	res, err := vm.Exec(ctx, "sh", "-c", string(cmds))
	if err != nil {
		return fmt.Errorf("linuxtest: replay txtar: exec: %w", err)
	}
	got := strings.TrimSuffix(res.Stdout+res.Stderr, "\n")
	want := strings.TrimSuffix(string(wantBytes), "\n")
	if got != want {
		return fmt.Errorf("linuxtest: replay txtar: output mismatch:\ngot:  %q\nwant: %q", got, want)
	}
	return nil
}

func mkdirAllFS(fsys *FS, dir string) error {
	if dir == "." || dir == "" {
		return nil
	}
	parts := strings.Split(dir, "/")
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur += "/" + p
		}
		if err := fsys.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

func isPlainTxtarText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		return false
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return false
	}
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		if _, ok := parseTxtarMarker(string(line)); ok {
			return false
		}
	}
	return true
}

func writeTxtarSection(buf *bytes.Buffer, name string, data []byte) {
	fmt.Fprintf(buf, "-- %s --\n", name)
	buf.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		buf.WriteByte('\n')
	}
}

func parseTxtarMarker(line string) (string, bool) {
	if !strings.HasPrefix(line, "-- ") || !strings.HasSuffix(line, " --") {
		return "", false
	}
	name := strings.TrimSpace(line[3 : len(line)-3])
	if name == "" {
		return "", false
	}
	return name, true
}

func parseTxtar(data []byte) (comment string, files map[string][]byte, err error) {
	files = map[string][]byte{}
	var commentBuf bytes.Buffer
	var curName string
	var curBuf bytes.Buffer
	inFile := false

	raw := string(data)
	for len(raw) > 0 {
		var line string
		if nl := strings.IndexByte(raw, '\n'); nl >= 0 {
			line = raw[:nl+1]
			raw = raw[nl+1:]
		} else {
			line = raw
			raw = ""
		}
		trimmed := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if name, ok := parseTxtarMarker(trimmed); ok {
			if inFile {
				files[curName] = bytes.Clone(curBuf.Bytes())
				curBuf.Reset()
			}
			curName = name
			inFile = true
			continue
		}
		if inFile {
			curBuf.WriteString(line)
		} else {
			commentBuf.WriteString(line)
		}
	}
	if inFile {
		files[curName] = bytes.Clone(curBuf.Bytes())
	}
	return commentBuf.String(), files, nil
}
