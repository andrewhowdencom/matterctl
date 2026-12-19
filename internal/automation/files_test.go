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
	path := filepath.Join(dir, "automations.yaml")
	if err := writeLegacyBindings(t, path, map[string]api.BindingInputs{"test": buttonInputs(), "invalid": {"button": {endpoint("2", 0)}}}); err != nil {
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

func TestDefaultFileMigration(t *testing.T) {
	for _, format := range []string{"endpoints", "instances"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			old := filepath.Join(dir, "bindings.yaml")
			path := filepath.Join(dir, "automations.yaml")
			var legacy []Config
			if format == "endpoints" {
				legacy = []Config{buttonConfig()}
				if err := writeLegacyBindings(t, old, map[string]api.BindingInputs{"test": buttonInputs()}); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := writeAutomations(old, automationFile{Automations: []savedAutomation{{Config: buttonConfig(), Inputs: buttonInputs()}}}); err != nil {
					t.Fatal(err)
				}
			}
			set, err := LoadDefaultPrograms(t.Context(), dir, legacy, dir)
			if err != nil || len(set.Programs) != 1 || set.Programs[0].Engine == nil || set.path != path {
				t.Fatalf("preview: %+v %v", set, err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("preview wrote the new file")
			}
			if err := set.Migrate(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(old); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(old, []byte("["), 0600); err != nil {
				t.Fatal(err)
			}
			saved, err := LoadDefaultPrograms(t.Context(), dir, nil, dir)
			if err != nil || saved.migrate || len(saved.Programs) != 1 || saved.Programs[0].Info.Revision != set.Programs[0].Info.Revision {
				t.Fatalf("restart: %+v %v", saved, err)
			}
		})
	}
}
