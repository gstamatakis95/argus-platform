// Puts the app on a new Temper server, in two steps with Temper's own admission between them. start-temper.sh runs
// them.

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Setup is where the app is, kept in setup.json.
type Setup struct {
	URL    string `json:"url"`
	Tenant string `json:"tenant"`
	App    string `json:"app"`
}

// setupFile is the name of the file in the folder.
const setupFile = "setup.json"

// readSetup reads the file.
func readSetup(dir string) (Setup, error) {
	var s Setup
	root, err := os.OpenRoot(dir)
	if err != nil {
		return s, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(setupFile)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(raw, &s)
}

// Register makes a tenant that trusts our issuer, and an app in it. It gives the name of the folder in which the
// server looks for the verdicts of the app.
func Register(ctx context.Context, dir, url string) (string, error) {
	keys, err := ReadKeys(dir)
	if err != nil {
		return "", err
	}
	platform, err := keys.platform()
	if err != nil {
		return "", err
	}
	s, c := Setup{URL: url}, &http.Client{Timeout: time.Minute}
	if err := post(ctx, c, platform, url+"/tenants", struct{}{}, &s); err != nil {
		return "", fmt.Errorf("make a tenant: %w", err)
	}
	x, y, err := point(keys.people)
	if err != nil {
		return "", err
	}
	issuer := map[string]any{"issuer": peopleIssuer, "audience": "records", "signs_people_in": true,
		"keys": []map[string]string{{"kid": keyID, "crv": "P-256", "x": x, "y": y}}}
	if err := post(ctx, c, platform, url+"/tenants/"+s.Tenant+"/issuers", issuer, nil); err != nil {
		return "", fmt.Errorf("trust the issuer: %w", err)
	}
	owner, err := keys.person(ann)
	if err != nil {
		return "", err
	}
	name := map[string]string{"readable_name": "argus follow-ups"}
	if err := post(ctx, c, owner, url+"/apps", name, &s); err != nil {
		return "", fmt.Errorf("make the app: %w", err)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	folder := fmt.Sprintf("t%032s-a%032s-", s.Tenant, s.App)
	return folder, os.WriteFile(filepath.Join(dir, setupFile), raw, 0o600)
}

// Deploy hands the app to the server, waits until it is taken and names the reviewers.
func Deploy(ctx context.Context, dir, spec string) error {
	t, err := OpenTemper(dir)
	if err != nil {
		return err
	}
	platform, err := t.keys.platform()
	if err != nil {
		return err
	}
	owner, err := t.keys.person(ann)
	if err != nil {
		return err
	}
	app := t.setup.URL + "/apps/" + t.setup.App
	if err := t.deploy(ctx, owner, app+"/bundles", spec); err != nil {
		return err
	}
	grant := map[string]string{"issuer": peopleIssuer, "subject": ann.Name, "role": "owner"}
	grants := t.setup.URL + "/tenants/" + t.setup.Tenant + "/apps/" + t.setup.App + "/grants"
	if err := post(ctx, t.client, platform, grants, grant, nil); err != nil {
		return fmt.Errorf("make %s the owner: %w", ann, err)
	}
	for _, r := range reviewers {
		grant := map[string]string{"subject": r.Name, "role": "reviewer"}
		if err := post(ctx, t.client, owner, app+"/grants", grant, nil); err != nil {
			return fmt.Errorf("make %s a reviewer: %w", r, err)
		}
	}
	return nil
}

// deploy sends the app until the server says that it runs it, each time under the same key.
func (t *Temper) deploy(ctx context.Context, owner, address, spec string) error {
	text, err := os.ReadFile(filepath.Clean(spec))
	if err != nil {
		return err
	}
	key := rand.Text()
	for range 40 {
		var res struct {
			Taken bool `json:"nodes_confirmed"`
		}
		if err := postOnce(ctx, t.client, owner, key, address, text, &res); err != nil {
			return fmt.Errorf("deploy the app: %w", err)
		}
		if res.Taken {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("the server did not take the app in ten seconds")
}
