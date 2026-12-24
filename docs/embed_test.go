// Test of the menu of the guides.

package docs

import (
	"encoding/json"
	"io/fs"
	"slices"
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
	listed := []string{"README.md"}
	for _, g := range menu.Groups {
		for _, p := range g.Pages {
			listed = append(listed, p.File)
		}
	}
	there, err := fs.Glob(Files, "*.md")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(listed)
	slices.Sort(there)
	if !slices.Equal(listed, there) {
		t.Errorf("the menu has %v, the folder has %v", listed, there)
	}
}
