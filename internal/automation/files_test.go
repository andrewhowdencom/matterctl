package automation

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func TestLoadPrograms(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.star"), []byte("this is not valid !!!"), 0600); err != nil {
		t.Fatal(err)
	}
	good := buttonConfig()
	invalid := buttonConfig()
	invalid.ID = "invalid"
	path := filepath.Join(dir, "bindings.yaml")
	if err := writeBindings(path, map[string]api.BindingInputs{"test": buttonInputs(), "invalid": {"button": {endpoint("2", 0)}}}); err != nil {
		t.Fatal(err)
	}
	programs, err := LoadPrograms(t.Context(), dir, []Config{{ID: "broken", Type: "bad"}, good, invalid, {ID: "traversal", Type: "../elsewhere"}}, path)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range programs.Programs {
		if (p.Engine != nil) != (i == 1) || (p.Info.Error == "") != (i == 1) {
			t.Fatalf("program %d: %+v", i, p)
		}
	}
	if _, err := LoadPrograms(t.Context(), dir, []Config{good, good}, path); err == nil {
		t.Fatal("duplicate id accepted")
	}
	if _, err := LoadPrograms(t.Context(), dir, []Config{{ID: "../id"}}, path); err == nil {
		t.Fatal("invalid id accepted")
	}
}
