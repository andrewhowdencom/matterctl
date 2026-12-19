package automation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPrograms(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.star"), []byte("this is not valid !!!"), 0600); err != nil {
		t.Fatal(err)
	}
	good := buttonConfig()
	invalid := buttonConfig()
	invalid.ID = "invalid"
	invalid.Inputs["button"] = endpoint("2", 0)
	programs, err := LoadPrograms(t.Context(), dir, []Config{{ID: "broken", Type: "bad"}, good, invalid, {ID: "traversal", Type: "../elsewhere"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range programs {
		if (p.Engine != nil) != (i == 1) || (p.Info.Error == "") != (i == 1) {
			t.Fatalf("program %d: %+v", i, p)
		}
	}
	if _, err := LoadPrograms(t.Context(), dir, []Config{good, good}); err == nil {
		t.Fatal("duplicate id accepted")
	}
	if _, err := LoadPrograms(t.Context(), dir, []Config{{ID: "../id"}}); err == nil {
		t.Fatal("invalid id accepted")
	}
}
