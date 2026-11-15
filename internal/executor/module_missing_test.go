package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingModulesSkipsGoModOnlyAndPresent(t *testing.T) {
	cache := t.TempDir()
	os.MkdirAll(filepath.Join(cache, "github.com/!burnt!sushi/toml@v1.3.2"), 0o755)
	sum := strings.Join([]string{
		"github.com/BurntSushi/toml v1.3.2 h1:a=",
		"github.com/BurntSushi/toml v1.3.2/go.mod h1:b=",
		"github.com/pion/rtp v1.8.1 h1:c=",
		"github.com/pion/rtp v1.8.1/go.mod h1:d=",
		"gopkg.in/yaml.v3 v3.0.1/go.mod h1:e=",
	}, "\n")
	got, err := MissingModules([]byte(sum), cache)
	if err != nil || strings.Join(got, ",") != "github.com/pion/rtp@v1.8.1" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := MissingModules([]byte("bad line"), cache); err == nil {
		t.Fatal("malformed go.sum accepted")
	}
}
