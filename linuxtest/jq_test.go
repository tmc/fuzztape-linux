package linuxtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tmc/fuzztape"
	"github.com/tmc/fuzztape/model"
	linux "github.com/tmc/go-linux/fuzztapelinux"
	"github.com/tmc/go-linux/fuzztapelinux/oci"
)

// The jq tests check a JSON normalizer written in Go against jq 1.7.1,
// kept running in a machine as the reference: both print each input
// document compactly, as jq -c . does. They pull ghcr.io/jqlang/jq:1.7.1
// and run only with LINUXTEST_JQ=1.

const jqImage = "ghcr.io/jqlang/jq:1.7.1"

var (
	jqOnce sync.Once
	jqFix  *Fixture
	jqErr  error
)

func jqFixture(t TB) *Fixture {
	if os.Getenv("LINUXTEST_JQ") != "1" {
		if tt, ok := t.(*testing.T); ok {
			tt.Skip("set LINUXTEST_JQ=1 to pull and run " + jqImage)
		}
	}
	jqOnce.Do(func() {
		ctx := context.Background()
		img, err := oci.Open(jqImage, oci.Options{})
		if errors.Is(err, oci.ErrNotCached) {
			img, err = oci.Pull(ctx, jqImage, oci.Options{})
		}
		if err != nil {
			jqErr = err
			return
		}
		jqFix, jqErr = NewFixture(ctx, linux.Config{Image: img}, nil)
	})
	if jqErr != nil {
		t.Fatalf("%v", jqErr)
	}
	return jqFix
}

// jqPipe returns jq -c . running in a machine of its own, for the rest
// of the test.
func jqPipe(t *testing.T) *Pipe {
	return jqFixture(t).Pipe(t, linux.Config{}, "/jq", "-c", "--unbuffered", ".")
}

// jq returns jq's answer to doc, or "error: " and the error.
func jq(p *Pipe, doc string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := p.Call(ctx, []byte(doc))
	if err != nil {
		return "error: " + err.Error()
	}
	return string(out)
}

// normalizer prints a JSON document compactly, as jq 1.7.1's jq -c .
// does. It reads the document with encoding/json and writes it itself:
// encoding/json differs from jq in each of the ways listed in
// TestJQDifferences.
//
// With plant set, it has a planted bug: a number whose adjusted
// exponent is -6 (0.000001, 1.5e-6) is printed in scientific notation,
// which jq keeps plain.
type normalizer struct{ plant bool }

func (n normalizer) normalize(doc string) (string, error) {
	d := json.NewDecoder(strings.NewReader(doc))
	d.UseNumber()
	v, err := decodeValue(d)
	if err != nil {
		return "", err
	}
	if _, err := d.Token(); err != io.EOF {
		return "", fmt.Errorf("data after the document")
	}
	var b strings.Builder
	n.encode(&b, v)
	return b.String(), nil
}

// A member is a field of an object, kept in order.
type member struct {
	key string
	val any
}

// decodeValue reads one value, keeping an object's fields in the order
// they first appear; a repeated key keeps its first place and its last
// value, as in jq.
func decodeValue(d *json.Decoder) (any, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('['):
		arr := []any{}
		for d.More() {
			v, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		_, err := d.Token()
		return arr, err
	case json.Delim('{'):
		obj := []member{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			i := 0
			for i < len(obj) && obj[i].key != k.(string) {
				i++
			}
			if i == len(obj) {
				obj = append(obj, member{key: k.(string)})
			}
			obj[i].val = v
		}
		_, err := d.Token()
		return obj, err
	}
	return tok, nil
}

func (n normalizer) encode(b *strings.Builder, v any) {
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case json.Number:
		b.WriteString(n.number(string(v)))
	case string:
		quote(b, v)
	case []any:
		b.WriteByte('[')
		for i, e := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			n.encode(b, e)
		}
		b.WriteByte(']')
	case []member:
		b.WriteByte('{')
		for i, m := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			quote(b, m.key)
			b.WriteByte(':')
			n.encode(b, m.val)
		}
		b.WriteByte('}')
	}
}

// number prints a JSON number literal as jq 1.7.1 prints one it has not
// computed with: the literal read as a decimal (decNumber's), printed
// in the General Decimal Arithmetic's to-scientific-string form.
func (n normalizer) number(lit string) string {
	neg := strings.HasPrefix(lit, "-")
	lit = strings.TrimPrefix(lit, "-")
	mant, exp, _ := strings.Cut(strings.ToLower(lit), "e")
	e := 0
	if exp != "" {
		e, _ = strconv.Atoi(exp) // the decoder checked the syntax
	}
	whole, frac, _ := strings.Cut(mant, ".")
	coef := strings.TrimLeft(whole+frac, "0")
	if coef == "" {
		coef = "0"
	}
	e -= len(frac)
	adjusted := e + len(coef) - 1

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	plain := adjusted >= -6
	if n.plant {
		plain = adjusted > -6
	}
	switch {
	case e <= 0 && plain:
		// Plain notation: the point goes len(coef)+e digits in.
		switch point := len(coef) + e; {
		case e == 0:
			b.WriteString(coef)
		case point > 0:
			b.WriteString(coef[:point] + "." + coef[point:])
		default:
			b.WriteString("0." + strings.Repeat("0", -point) + coef)
		}
	default:
		b.WriteString(coef[:1])
		if len(coef) > 1 {
			b.WriteString("." + coef[1:])
		}
		b.WriteByte('E')
		if adjusted >= 0 {
			b.WriteByte('+')
		}
		b.WriteString(strconv.Itoa(adjusted))
	}
	return b.String()
}

// quote writes s as a JSON string, escaped as jq escapes it: the quote,
// the backslash and the control characters, U+007F among them; every
// other rune is written as itself.
func quote(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// jsonDoc generates one-line JSON documents, spelled every way the
// grammar allows: numbers with and without fractions and exponents,
// strings with their characters raw or escaped, whitespace between
// tokens, objects with repeated keys. It does not generate what jq
// refuses or reads otherwise than encoding/json (see
// TestJQDifferences): lone surrogates, invalid UTF-8, raw newlines, more
// than one document, nesting deeper than 256, or exponents beyond
// decNumber's range.
func jsonDoc(t *fuzztape.Tape) string {
	var b strings.Builder
	space(t, &b)
	value(t, &b, 4)
	space(t, &b)
	return b.String()
}

func space(t *fuzztape.Tape, b *strings.Builder) {
	if t.IntN(4) == 3 {
		b.WriteString(fuzztape.Pick(t, []string{" ", "\t", "  ", "\r", " \t "}))
	}
}

func value(t *fuzztape.Tape, b *strings.Builder, depth int) {
	kinds := 4
	if depth > 0 {
		kinds = 6
	}
	switch t.IntN(kinds) {
	case 0:
		b.WriteString(fuzztape.Pick(t, []string{"null", "true", "false"}))
	case 1, 2:
		number(t, b)
	case 3:
		str(t, b)
	case 4:
		b.WriteByte('[')
		for i := range t.IntN(4) {
			if i > 0 {
				b.WriteByte(',')
			}
			space(t, b)
			value(t, b, depth-1)
			space(t, b)
		}
		b.WriteByte(']')
	case 5:
		b.WriteByte('{')
		for i := range t.IntN(4) {
			if i > 0 {
				b.WriteByte(',')
			}
			space(t, b)
			if t.Bool() {
				str(t, b)
			} else {
				// Few keys, so that they repeat.
				b.WriteString(fuzztape.Pick(t, []string{`"a"`, `"b"`, `"\u0061"`, `""`}))
			}
			space(t, b)
			b.WriteByte(':')
			space(t, b)
			value(t, b, depth-1)
			space(t, b)
		}
		b.WriteByte('}')
	}
}

func digits(t *fuzztape.Tape, b *strings.Builder, n int) {
	for range n {
		b.WriteByte('0' + byte(t.IntN(10)))
	}
}

func number(t *fuzztape.Tape, b *strings.Builder) {
	if t.IntN(4) == 3 {
		b.WriteByte('-')
	}
	if d := t.IntN(4); d == 0 {
		b.WriteByte('0')
	} else {
		b.WriteByte('1' + byte(t.IntN(9)))
		// Up to 39 more digits, past float64's and int64's precision.
		digits(t, b, fuzztape.Pick(t, []int{0, 1, 2, 5, 15, 17, 19, 25, 39}))
	}
	if t.Bool() {
		b.WriteByte('.')
		digits(t, b, 1+t.IntN(12))
	}
	if t.Bool() {
		b.WriteString(fuzztape.Pick(t, []string{"e", "E"}))
		b.WriteString(fuzztape.Pick(t, []string{"", "+", "-"}))
		if t.IntN(4) == 3 {
			b.WriteByte('0')
		}
		b.WriteString(strconv.Itoa(fuzztape.Pick(t, []int{0, 1, 2, 3, 5, 6, 7, 9, 10, 20, 100, 308, 309, 324, 400, 999})))
	}
}

// strRunes are the runes strings are made of, those where printers
// differ first.
var strRunes = []rune{
	'a', 'Z', '0', ' ', '"', '\\', '/', '<', '>', '&', '\'',
	0, '\b', '\t', '\n', '\f', '\r', 0x1b, 0x1f, 0x7f, 0x80, 0x9f, 0xa0, 0xe9, 0xad,
	0x2028, 0x2029, 0xfeff, utf8.RuneError, 0xffff, 0x10000, 0x1f600, utf8.MaxRune,
}

func str(t *fuzztape.Tape, b *strings.Builder) {
	b.WriteByte('"')
	for range t.IntN(6) {
		r := fuzztape.Pick(t, strRunes)
		switch t.IntN(3) {
		case 0: // raw, if the grammar allows it
			if r >= 0x20 && r != '"' && r != '\\' {
				b.WriteRune(r)
				continue
			}
			fallthrough
		case 1: // a short escape, if there is one
			if s, ok := shortEscapes[r]; ok {
				b.WriteString(s)
				continue
			}
			fallthrough
		default: // \uXXXX, a pair for a rune past U+FFFF
			hex := fuzztape.Pick(t, []string{`\u%04x`, `\u%04X`})
			if r > 0xffff {
				r -= 0x10000
				fmt.Fprintf(b, hex+hex, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
			} else {
				fmt.Fprintf(b, hex, r)
			}
		}
	}
	b.WriteByte('"')
}

var shortEscapes = map[rune]string{
	'"': `\"`, '\\': `\\`, '/': `\/`, '\b': `\b`, '\f': `\f`, '\n': `\n`, '\r': `\r`, '\t': `\t`,
}

// jqMachine compares the normalizer with jq on generated documents.
func jqMachine(p *Pipe, plant bool) fuzztape.Machine[model.Pair[normalizer, *Pipe]] {
	return fuzztape.Machine[model.Pair[normalizer, *Pipe]]{
		Name: "FuzzJQ",
		Init: func(*fuzztape.T) model.Pair[normalizer, *Pipe] {
			return model.Pair[normalizer, *Pipe]{SUT: normalizer{plant: plant}, Model: p}
		},
		Ops: []fuzztape.Op[model.Pair[normalizer, *Pipe]]{
			model.Op("normalize", jsonDoc,
				func(t *fuzztape.T, n normalizer, doc string) string {
					out, err := n.normalize(doc)
					if err != nil {
						return "error: " + err.Error()
					}
					return out
				},
				func(t *fuzztape.T, p *Pipe, doc string) string { return jq(p, doc) }),
		},
		MaxOps: 4,
	}
}

// jqIters is the number of cases of every jq run: the control, with no
// plant, and the run that must find the plant.
func jqIters() int { return iters(2000) }

// TestJQ is the control: without the plant, the normalizer agrees with
// jq on every generated document.
func TestJQ(t *testing.T) {
	jqMachine(jqPipe(t), false).Run(t, jqIters())
}

func TestJQFindsPlant(t *testing.T) {
	p := jqPipe(t)
	start := time.Now()
	// One op, the failing document, nearly always. fuzztape's shrinker
	// at times keeps a passing op before it: TestJQPlanted with
	// -fuzztape.seed=1796851771425564000 shrinks to 2 ops, though its
	// last 15 bytes fail alone.
	r, _ := checkFinds(t, "TestJQPlanted", jqMachine(p, true), ops(2), "LINUXTEST_JQ=1")
	t.Logf("find+shrink+10 replays: %v wall", time.Since(start))
	// The failure must be the plant, not some other difference: a
	// number the normalizer prints in scientific notation with exponent
	// -6, which jq prints plain.
	msg := r.Failure.Error()
	got, want, _ := strings.Cut(msg, ", model says ")
	if !strings.Contains(got, "E-6") || strings.Contains(want, "E") || strings.HasPrefix(want, "error") {
		t.Fatalf("shrunk failure is not the plant: %s", msg)
	}
}

func TestJQPlanted(t *testing.T) {
	if !isChild("TestJQPlanted") {
		t.Skip("run by TestJQFindsPlant")
	}
	jqMachine(jqPipe(t), true).Run(t, jqIters())
}

// TestJQPlantTrigger checks that the plant is reachable: jq and the
// normalizer agree on a number with adjusted exponent -6 until the
// plant is set.
func TestJQPlantTrigger(t *testing.T) {
	p := jqPipe(t)
	for _, doc := range []string{"1e-6", "0.0000015", "[0E-6]"} {
		want := jq(p, doc)
		if got, _ := (normalizer{}).normalize(doc); got != want {
			t.Errorf("normalize(%q) = %q, jq says %q", doc, got, want)
		}
		if got, _ := (normalizer{plant: true}).normalize(doc); got == want {
			t.Errorf("planted normalize(%q) = %q, the same as jq", doc, got)
		}
	}
}

// TestJQDifferences lists where jq 1.7.1's jq -c . and a round trip
// through encoding/json (Decoder.UseNumber, an Encoder with
// SetEscapeHTML(false)) differ, and checks that the normalizer prints
// what jq does where jsonDoc can generate the input. The rest jsonDoc
// does not generate.
func TestJQDifferences(t *testing.T) {
	p := jqPipe(t)
	deep := strings.Repeat("[", 257) + strings.Repeat("]", 257)
	for _, tt := range []struct {
		name     string
		in       string
		jq       string // jq's output, or an error's prefix
		stdlib   string // encoding/json's output, or an error's prefix
		excluded bool   // jsonDoc does not generate it
	}{
		{"exponent", "1e2", "1E+2", "1e2", false},
		{"exponent plain", "1e-2", "0.01", "1e-2", false},
		{"exponent folded", "0.1e1", "1", "0.1e1", false},
		{"exponent scaled", "123.456e7", "1.23456E+9", "123.456e7", false},
		{"small scientific", "0.0000001", "1E-7", "0.0000001", false},
		{"zero exponent", "0e5", "0E+5", "0e5", false},
		{"negative zero exponent", "-0e0", "-0", "-0e0", false},
		{"exponent leading zero", "1E07", "1E+7", "1E07", false},
		{"trailing zeros kept", "1.50", "1.50", "1.50", false},
		{"large int kept", "123456789012345678901234567890", "123456789012345678901234567890", "123456789012345678901234567890", false},
		{"line separators", "\"\u2028\u2029\"", "\"\u2028\u2029\"", `"\u2028\u2029"`, false},
		{"DEL", "\"\x7f\"", `"\u007f"`, "\"\x7f\"", false},
		{"key order", `{"b":1,"a":2}`, `{"b":1,"a":2}`, `{"a":2,"b":1}`, false},
		{"repeated key", `{"b":1,"a":2,"b":3}`, `{"b":3,"a":2}`, `{"a":2,"b":3}`, false},
		{"exponent overflow", "1e9999999999", "1.7976931348623157e+308", "1e9999999999", true},
		{"lone high surrogate", `"\ud800x"`, "error: ", "\"\ufffdx\"", true},
		{"invalid UTF-8", "\"\xed\xa0\x80\"", "\"\ufffd\"", "\"\ufffd\ufffd\ufffd\"", true},
		{"depth over 256", deep, "error: ", deep, true},
		{"two documents", "1 2", "1", "1", true}, // jq answers twice
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := jq(p, tt.in); got != tt.jq && !(strings.HasSuffix(tt.jq, ": ") && strings.HasPrefix(got, tt.jq)) {
				t.Errorf("jq: %q, want %q", got, tt.jq)
			}
			if tt.name == "two documents" {
				p.Kill() // drop jq's second answer
			}
			if got := stdlibRoundTrip(tt.in); got != tt.stdlib {
				t.Errorf("encoding/json: %q, want %q", got, tt.stdlib)
			}
			if !tt.excluded {
				if got, err := (normalizer{}).normalize(tt.in); got != tt.jq {
					t.Errorf("normalize: %q, %v, want %q", got, err, tt.jq)
				}
			}
		})
	}
}

func stdlibRoundTrip(doc string) string {
	d := json.NewDecoder(strings.NewReader(doc))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return "error: " + err.Error()
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// TestJQPipeTiming measures the warm pipe: the time of a Call of
// generated documents, and the time from a crash of jq to its next
// answer. It only reports; the numbers mean something only on a quiet
// machine.
func TestJQPipeTiming(t *testing.T) {
	if os.Getenv("LINUXTEST_JQ_TIMING") != "1" {
		t.Skip("set LINUXTEST_JQ_TIMING=1 to measure")
	}
	p := jqPipe(t)
	r := rand.New(rand.NewPCG(1, 2))
	docs := make([]string, 10000)
	for i := range docs {
		b := make([]byte, 256)
		for j := range b {
			b[j] = byte(r.IntN(256))
		}
		docs[i] = jsonDoc(fuzztape.New(b))
	}
	for _, d := range docs[:500] {
		jq(p, d)
	}
	lat := make([]time.Duration, len(docs))
	start := time.Now()
	for i, d := range docs {
		t0 := time.Now()
		if out := jq(p, d); strings.HasPrefix(out, "error: ") {
			t.Fatalf("jq(%q): %s", d, out)
		}
		lat[i] = time.Since(t0)
	}
	total := time.Since(start)
	t.Logf("warm calls: n=%d total=%v req/s=%.0f %s", len(docs), total, float64(len(docs))/total.Seconds(), quantiles(lat))

	// A crash: jq killed, or jq exiting on input it cannot parse. Each
	// is timed from the crash to the next good answer.
	const reps = 30
	var killed, exited []time.Duration
	for range reps {
		jq(p, "1")
		t0 := time.Now()
		p.Kill()
		if out := jq(p, "1"); out != "1" {
			t.Fatalf("after kill: %q", out)
		}
		killed = append(killed, time.Since(t0))

		t0 = time.Now()
		if out := jq(p, "]"); !strings.HasPrefix(out, "error: ") {
			t.Fatalf("jq answered %q to a broken document", out)
		}
		if out := jq(p, "1"); out != "1" {
			t.Fatalf("after exit: %q", out)
		}
		exited = append(exited, time.Since(t0))
	}
	t.Logf("kill to next answer: n=%d %s", reps, quantiles(killed))
	t.Logf("broken document to next answer: n=%d %s", reps, quantiles(exited))
	t.Logf("jq starts: %d", p.Starts())
}

// quantiles describes durations by their p50, p99 and maximum.
func quantiles(d []time.Duration) string {
	s := slices.Clone(d)
	slices.Sort(s)
	q := func(f float64) time.Duration { return s[int(f*float64(len(s)-1))] }
	return fmt.Sprintf("p50=%v p99=%v max=%v", q(0.50), q(0.99), s[len(s)-1])
}
