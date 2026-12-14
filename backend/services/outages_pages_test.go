package services

import (
	"encoding/json"
	"os"
	"testing"
)

// The public "Is <service> down?" pages state what we call and which status
// page we read: a page that drifts from the measured list makes a false claim.
func TestOutageTargets_MatchPublicServicePages(t *testing.T) {
	raw, err := os.ReadFile("../../frontend/src/seo/tracked-services.json")
	if err != nil {
		t.Fatalf("read pages list: %v", err)
	}
	var pages []struct {
		Slug       string `json:"slug"`
		Name       string `json:"name"`
		Category   string `json:"category"`
		URL        string `json:"url"`
		Official   bool   `json:"official"`
		StatusPage string `json:"status_page"`
		Component  string `json:"component"`
	}
	if err := json.Unmarshal(raw, &pages); err != nil {
		t.Fatalf("parse pages list: %v", err)
	}
	targets, err := LoadOutageTargets()
	if err != nil {
		t.Fatal(err)
	}

	bySlug := map[string]int{}
	for i, p := range pages {
		bySlug[p.Slug] = i
	}
	measured := 0
	for _, target := range targets {
		if target.Control {
			continue
		}
		measured++
		i, ok := bySlug[target.Slug]
		if !ok {
			t.Errorf("%s: measured but has no public page", target.Slug)
			continue
		}
		p := pages[i]
		if p.Name != target.Name || p.Category != target.Category || p.URL != target.URL || p.Component != target.Component {
			t.Errorf("%s: page says %q %q %q %q, list says %q %q %q %q", target.Slug,
				p.Name, p.Category, p.URL, p.Component, target.Name, target.Category, target.URL, target.Component)
		}
		if p.Official != (target.StatusPage != "") {
			t.Errorf("%s: page official=%v, list statuspage=%q", target.Slug, p.Official, target.StatusPage)
		}
		// Non-Atlassian readers may poll an API URL: the page links the human one instead.
		if target.Format == "" && p.StatusPage != target.StatusPage {
			t.Errorf("%s: page links %q, list reads %q", target.Slug, p.StatusPage, target.StatusPage)
		}
	}
	if measured != len(pages) {
		t.Errorf("%d public pages for %d measured services", len(pages), measured)
	}
}
