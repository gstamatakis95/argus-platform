// Tests of the menu of the guides, and of the links to them in the README.

package docs

import (
	"encoding/json"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestEveryGuideIsInTheMenu compares the guides with site.json, in both directions. A guide that is not in the menu is
// on no page of the public site, and a wrong name in the menu hides all guides.
func TestEveryGuideIsInTheMenu(t *testing.T) {
	data, err := Files.ReadFile("site.json")
	if err != nil {
		t.Fatal(err)
	}
	var menu struct {
		Groups []struct {
			Pages []struct {
				File string `json:"file"`
			} `json:"pages"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(data, &menu); err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, g := range menu.Groups {
		for _, p := range g.Pages {
			listed = append(listed, "pages/"+p.File)
		}
	}
	there, err := fs.Glob(Files, "pages/*")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(listed)
	slices.Sort(there)
	if !slices.Equal(listed, there) {
		t.Errorf("the menu has %v, the folder has %v", listed, there)
	}
}

// published matches the README's links to these guides on the public site.
var published = regexp.MustCompile(`https://argus-docs\.[a-z.-]+/docs/platform/([^)#/]*)/?(?:#([^)]+))?\)`)

// TestReadmeLinksLeadToGuides finds every guide and heading that the README names on the public site.
func TestReadmeLinksLeadToGuides(t *testing.T) {
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	links := published.FindAllStringSubmatch(string(readme), -1)
	if len(links) == 0 {
		t.Fatal("the README links no guide")
	}
	for _, m := range links {
		page, err := Files.ReadFile("pages/" + m[1] + ".html")
		if err != nil {
			t.Error(err)
		} else if m[2] != "" && !strings.Contains(string(page), `id="`+m[2]+`"`) {
			t.Errorf("%s has no heading %s", m[1], m[2])
		}
	}
}
