package spectrace_test

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/internal/spectrace"
)

func TestLoadDirAndDecoders(t *testing.T) {
	RegisterTestingT(t)

	dir := t.TempDir()
	sample := `{
		"#meta": {"format": "ITF"},
		"vars": ["count", "items", "labels", "action", "pair"],
		"states": [
			{
				"#meta": {"index": 0},
				"count": {"#bigint": "3"},
				"items": {"#set": ["a", "b"]},
				"labels": {"#map": [["vm1", {"ok": true}]]},
				"action": {"tag": "Create", "value": "vm1"},
				"pair": {"#tup": ["k1", "v1"]}
			}
		]
	}`

	Expect(os.WriteFile(filepath.Join(dir, "trace_1.itf.json"), []byte(sample), 0o600)).To(Succeed())

	traces, err := spectrace.LoadDir(dir)
	Expect(err).NotTo(HaveOccurred())
	Expect(traces).To(HaveLen(1))

	state := traces[0].States[0]
	Expect(state.Index).To(Equal(0))

	count, err := spectrace.Int(state.Values["count"])
	Expect(err).NotTo(HaveOccurred())
	Expect(count).To(Equal(3))

	items, err := spectrace.StringSet(state.Values["items"])
	Expect(err).NotTo(HaveOccurred())
	Expect(items).To(Equal(map[string]bool{"a": true, "b": true}))

	labels, err := spectrace.Map(state.Values["labels"])
	Expect(err).NotTo(HaveOccurred())
	rec, err := spectrace.Record(labels["vm1"])
	Expect(err).NotTo(HaveOccurred())
	okVal, err := spectrace.Bool(rec["ok"])
	Expect(err).NotTo(HaveOccurred())
	Expect(okVal).To(BeTrue())

	tag, payload, err := spectrace.Tag(state.Values["action"])
	Expect(err).NotTo(HaveOccurred())
	Expect(tag).To(Equal("Create"))
	Expect(spectrace.String(payload)).To(Equal("vm1"))

	pair, err := spectrace.Tuple(state.Values["pair"])
	Expect(err).NotTo(HaveOccurred())
	Expect(pair).To(HaveLen(2))
}

func TestLoadFile_EmptyStatesRejected(t *testing.T) {
	RegisterTestingT(t)

	path := filepath.Join(t.TempDir(), "empty.itf.json")
	Expect(os.WriteFile(path, []byte(`{"vars":["lastAction"],"states":[]}`), 0o600)).To(Succeed())

	_, err := spectrace.LoadFile(path)
	Expect(err).To(MatchError(spectrace.ErrInvalidITF))
}
