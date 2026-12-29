package version

import (
	"os"
	"regexp"
	"testing"
)

func TestChangelogDescribesVersion(t *testing.T) {
	b, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^## (\d+\.\d+\.\d+) `).FindSubmatch(b)
	if m == nil || string(m[1]) != Version {
		t.Errorf("a primeira versão do CHANGELOG.md deveria ser %s", Version)
	}
}
