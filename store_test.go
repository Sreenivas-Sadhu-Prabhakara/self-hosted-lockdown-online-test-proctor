package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Trap 23: a damaged or empty file is refused, never opened as an empty centre.
func TestStoreRefusesDamagedFiles(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"empty": "", "cut": `{"version":1,"proctorKey":"ab","papers":[`, "other": `{"permits":[]}`} {
		p := filepath.Join(dir, name+".json")
		os.WriteFile(p, []byte(content), 0o600)
		if _, err := OpenStore(p); err == nil {
			t.Errorf("%s file opened", name)
		}
	}
}

func TestStoreKeepsKeyAndRollsBackFailedWrites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d.json")
	s, err := OpenStore(p)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("data file mode %v", info.Mode().Perm())
	}
	var key string
	s.Read(func(d *Data) { key = d.ProctorKey })
	err = s.Write(func(d *Data) error {
		d.Papers = append(d.Papers, &Paper{ID: "x"})
		return errors.New("refused")
	})
	if err == nil {
		t.Fatal("error lost")
	}
	s.Read(func(d *Data) {
		if len(d.Papers) != 0 {
			t.Fatal("a failed write changed memory")
		}
	})
	again, err := OpenStore(p)
	if err != nil {
		t.Fatal(err)
	}
	again.Read(func(d *Data) {
		if d.ProctorKey != key || len(key) != 32 {
			t.Fatal("proctor key not kept across a restart")
		}
	})
	raw, _ := os.ReadFile(p)
	if strings.Contains(string(raw), `"x"`) {
		t.Fatal("failed write reached disk")
	}
}
