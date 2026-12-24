// The version of Proposals on Temper. Every rule about who may do what is in proposals.qnt and is checked by Temper, so
// this file only sends moves and passes on the answer.

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Temper keeps proposals in a running Temper server.
type Temper struct {
	keys   *Keys
	setup  Setup
	client *http.Client
}

// OpenTemper reads the folder that start-temper.sh made.
func OpenTemper(dir string) (*Temper, error) {
	keys, err := ReadKeys(dir)
	if err != nil {
		return nil, err
	}
	s, err := readSetup(dir)
	if err != nil {
		return nil, err
	}
	return &Temper{keys: keys, setup: s, client: &http.Client{Timeout: 30 * time.Second}}, nil
}

// Name says what keeps the proposals.
func (t *Temper) Name() string { return "Temper at " + t.setup.URL }

// Propose adds a proposal.
func (t *Temper) Propose(ctx context.Context, by Caller, id string, d Draft) error {
	err := t.move(ctx, by, id, "propose", d)
	var no *answered
	if errors.As(err, &no) && no.Code == "record_exists" {
		return ErrExists
	}
	return worded(err, by, "propose")
}

// Do makes a move.
func (t *Temper) Do(ctx context.Context, by Caller, id string, m Move) error {
	return worded(t.move(ctx, by, id, string(m), struct{}{}), by, m)
}

// move sends one move.
func (t *Temper) move(ctx context.Context, by Caller, id, name string, input any) error {
	token, err := t.keys.person(by)
	if err != nil {
		return err
	}
	return post(ctx, t.client, token, t.record(id)+"/App."+name, input, nil)
}

// record is the address of one proposal.
func (t *Temper) record(id string) string {
	return fmt.Sprintf("%s('%s')", t.set(), url.PathEscape(id))
}

// set is the address of all proposals.
func (t *Temper) set() string { return t.setup.URL + "/apps/" + t.setup.App + "/tdata/Proposal" }

// stored is a proposal as Temper gives it.
type stored struct {
	Proposal
	Updated int64 `json:"updated"`
}

// List gives every proposal.
func (t *Temper) List(ctx context.Context) ([]Proposal, error) {
	var res struct {
		Rows []struct {
			ID     string `json:"id"`
			Fields stored `json:"fields"`
		} `json:"rows"`
	}
	if err := t.get(ctx, t.set()+"?$top=1000", &res); err != nil {
		return nil, err
	}
	out := make([]Proposal, 0, len(res.Rows))
	for _, v := range res.Rows {
		p := v.Fields.Proposal
		p.ID, p.Updated = v.ID, time.UnixMilli(v.Fields.Updated)
		out = append(out, p)
	}
	return out, nil
}

// History gives what happened to a proposal.
func (t *Temper) History(ctx context.Context, id string) ([]Step, error) {
	var res struct {
		Moves []struct {
			Action string `json:"action"`
			Time   int64  `json:"time"`
			Fields struct {
				Phase Phase `json:"phase"`
			} `json:"fields"`
		} `json:"moves"`
	}
	if err := t.get(ctx, t.record(id)+"/$history", &res); err != nil {
		return nil, worded(err, ann, "read")
	}
	out := make([]Step, 0, len(res.Moves))
	for _, m := range res.Moves {
		out = append(out, Step{Move: m.Action, Phase: m.Fields.Phase, At: time.UnixMilli(m.Time)})
	}
	return out, nil
}

// get reads an address as Ann.
func (t *Temper) get(ctx context.Context, address string, out any) error {
	token, err := t.keys.person(ann)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	return send(t.client, token, req, out)
}

// answered is an answer of Temper that is no success.
type answered struct {
	Status int    `json:"-"`
	Code   string `json:"code"`
	Words  string `json:"words"`
}

// Error is the answer in words.
func (a *answered) Error() string {
	if a.Words != "" {
		return a.Words
	}
	return fmt.Sprintf("Temper answered %d %s", a.Status, a.Code)
}

// worded turns a refusal of Temper into a Refusal and leaves every other error as it is. The policy of the app speaks
// of its statements by number, so that refusal says who may not do what instead.
func worded(err error, by Caller, move Move) error {
	var no *answered
	switch {
	case !errors.As(err, &no) || no.Status >= http.StatusInternalServerError:
		return err
	case no.Code == "not_allowed":
		return refuse("The policy on Temper does not let %s %s this.", by, move)
	}
	return &Refusal{Words: no.Error()}
}

// post sends a write with a key of its own, so that Temper takes it once.
func post(ctx context.Context, c *http.Client, token, address string, body, out any) error {
	return postOnce(ctx, c, token, rand.Text(), address, body, out)
}

// postOnce sends a write under a key. The same key again gives the first answer again and writes nothing.
func postOnce(ctx context.Context, c *http.Client, token, key, address string, body, out any) error {
	raw, isRaw := body.([]byte)
	if !isRaw {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Idempotency-Key", key)
	return send(c, token, req, out)
}

// send makes a request and reads the answer into out, when there is one to read.
func send(c *http.Client, token string, req *http.Request, out any) error {
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		no := &answered{}
		_ = json.Unmarshal(raw, no)
		no.Status = res.StatusCode
		return no
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}
