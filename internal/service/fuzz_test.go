package service

import (
	"archive/zip"
	"bytes"
	"testing"
)

// FuzzReadZip: arbitrary ZIP archives never panic, never yield unsafe paths
// and respect the size limits (zip bombs, zip-slip; docs/en/operations.md).
func FuzzReadZip(f *testing.F) {
	mk := func(files map[string]string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for n, c := range files {
			w, _ := zw.Create(n)
			_, _ = w.Write([]byte(c))
		}
		_ = zw.Close()
		return buf.Bytes()
	}
	f.Add(mk(map[string]string{"plan/README.md": "# Plan\n", "plan/notes/a.md": "a"}))
	f.Add(mk(map[string]string{"../../etc/passwd.md": "x", "/abs.md": "y", ".git/config": "z"}))
	f.Add(mk(map[string]string{"a.md": string(bytes.Repeat([]byte("0"), 1<<16))}))
	f.Add([]byte("PK\x03\x04garbage"))
	s := &Service{opt: Options{Limits: Limits{MaxFileBytes: 1 << 15, MaxChangesetBytes: 1 << 20, MaxChangesetFiles: 100},
		Quota: QuotaOptions{IdeaMaxFiles: 50}, ImportMaxBytes: 1 << 18}}
	f.Fuzz(func(t *testing.T, data []byte) {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		files, _, err := s.readZip(zr)
		if err != nil {
			return
		}
		total := 0
		for p, c := range files {
			if len(p) == 0 || p[0] == '/' || bytes.Contains([]byte(p), []byte("..")) {
				t.Fatalf("unsafe path %q", p)
			}
			if len(c) > s.opt.Limits.MaxFileBytes {
				t.Fatalf("%s exceeds the file limit: %d", p, len(c))
			}
			total += len(c)
		}
		if len(files) > s.opt.Quota.IdeaMaxFiles || int64(total) > s.opt.ImportMaxBytes {
			t.Fatalf("limits exceeded: %d files, %d bytes", len(files), total)
		}
	})
}
