package services

import (
	"database/sql"
	_ "embed"
	"fmt"

	"github.com/lib/pq"
	"gopkg.in/yaml.v3"
)

// The outage tracker measures popular services from a dedicated organization,
// with plain HTTP checks the existing worker runs like any other.
const (
	OutagesOrgSlug         = "outages"
	outagesOrgName         = "Outage tracker"
	outagesRetentionDays   = 90
	outageCheckInterval    = 60
	outageCheckMaxAttempts = 3
	outageControlCategory  = "control"
	outageDefaultCategory  = "other"
)

//go:embed outages_targets.yaml
var outageTargetsYAML []byte

// OutageTarget is one measured service, as declared in outages_targets.yaml.
type OutageTarget struct {
	Slug       string `yaml:"slug"`
	Name       string `yaml:"name"`
	Category   string `yaml:"category"`
	URL        string `yaml:"url"`
	Expect     int    `yaml:"expect"`
	StatusPage string `yaml:"statuspage"`
	Component  string `yaml:"component"`
	Group      string `yaml:"group"`
	Format     string `yaml:"format"`
	Control    bool   `yaml:"-"`
}

// LoadOutageTargets returns the controls then the targets of the embedded list.
func LoadOutageTargets() ([]OutageTarget, error) {
	return parseOutageTargets(outageTargetsYAML)
}

func parseOutageTargets(data []byte) ([]OutageTarget, error) {
	var file struct {
		Controls []OutageTarget `yaml:"controls"`
		Targets  []OutageTarget `yaml:"targets"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOutageTargetsInvalid, err)
	}
	seen := map[string]bool{}
	all := make([]OutageTarget, 0, len(file.Controls)+len(file.Targets))
	for i := range file.Controls {
		file.Controls[i].Control = true
		file.Controls[i].Category = outageControlCategory
	}
	for _, t := range append(file.Controls, file.Targets...) {
		_, readable := officialReaders[t.Format]
		orphan := (t.Component != "" || t.Group != "" || t.Format != "") && t.StatusPage == ""
		// Only the Atlassian reader knows groups: another would ignore one in silence.
		misgrouped := t.Group != "" && t.Format != ""
		if t.Slug == "" || t.Name == "" || t.URL == "" || seen[t.Slug] || !readable || orphan || misgrouped {
			return nil, fmt.Errorf("%s: %w", t.Slug, ErrOutageTargetsInvalid)
		}
		if t.Category == "" {
			t.Category = outageDefaultCategory
		}
		seen[t.Slug] = true
		all = append(all, t)
	}
	return all, nil
}

// SyncOutageTargets makes the outages organization, its checks and the target rows match the list.
func SyncOutageTargets(db *sql.DB, targets []OutageTarget) error {
	orgID, err := ensureOutagesOrg(db)
	if err != nil {
		return err
	}
	slugs := make([]string, 0, len(targets))
	for _, t := range targets {
		if err := syncOutageTarget(db, orgID, t); err != nil {
			return fmt.Errorf("%s: %w: %w", t.Slug, ErrOutageTargetSync, err)
		}
		slugs = append(slugs, t.Slug)
	}
	// A target dropped from the list loses its check and its history.
	if _, err := db.Exec(`DELETE FROM services WHERE organization_id = $1 AND NOT (name = ANY($2))`,
		orgID, pq.Array(slugs)); err != nil {
		return fmt.Errorf("%w: %w", ErrOutageTargetSync, err)
	}
	return nil
}

// ensureOutagesOrg creates the tracker's organization, on the custom plan (no check cap, 90 days kept).
func ensureOutagesOrg(db *sql.DB) (int64, error) {
	var id int64
	var hasMembers bool
	_, err := db.Exec(`
		INSERT INTO organizations (name, slug, plan, custom_retention_days)
		VALUES ($1, $2, 'custom', $3)
		ON CONFLICT (slug) DO NOTHING`, outagesOrgName, OutagesOrgSlug, outagesRetentionDays)
	if err == nil {
		err = db.QueryRow(`
			SELECT o.id, EXISTS (SELECT 1 FROM users WHERE organization_id = o.id)
			    OR EXISTS (SELECT 1 FROM memberships WHERE organization_id = o.id)
			  FROM organizations o WHERE o.slug = $1`, OutagesOrgSlug).Scan(&id, &hasMembers)
	}
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrOutagesOrgSync, err)
	}
	// Someone's organization took the slug before it was reserved: never touch it.
	if hasMembers {
		return 0, ErrOutagesOrgSlugTaken
	}
	return id, nil
}

// syncOutageTarget upserts the check (named after the slug) then the target row.
// No latency threshold: slowness is not an outage on this page.
func syncOutageTarget(db *sql.DB, orgID int64, t OutageTarget) error {
	var expect *int
	if t.Expect != 0 {
		expect = &t.Expect
	}
	var serviceID int64
	err := db.QueryRow(`SELECT id FROM services WHERE organization_id = $1 AND name = $2`, orgID, t.Slug).Scan(&serviceID)
	switch {
	case err == sql.ErrNoRows:
		err = db.QueryRow(`
			INSERT INTO services (organization_id, name, display_name, type, host, service, service_interval, max_attempts, expected_status_code)
			VALUES ($1, $2, $3, 'http', $4, $2, $5, $6, $7) RETURNING id`,
			orgID, t.Slug, t.Name, t.URL, outageCheckInterval, outageCheckMaxAttempts, expect).Scan(&serviceID)
	case err == nil:
		_, err = db.Exec(`
			UPDATE services SET display_name = $2, host = $3, service_interval = $4, max_attempts = $5,
			       expected_status_code = $6, warning_threshold = NULL, critical_threshold = NULL, failure_threshold = NULL
			WHERE id = $1`, serviceID, t.Name, t.URL, outageCheckInterval, outageCheckMaxAttempts, expect)
	}
	if err != nil {
		return err
	}
	_, err = db.Exec(`
		INSERT INTO outage_targets (slug, name, category, control, service_id)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (slug) DO UPDATE SET name = $2, category = $3, control = $4, service_id = $5`,
		t.Slug, t.Name, t.Category, t.Control, serviceID)
	return err
}
