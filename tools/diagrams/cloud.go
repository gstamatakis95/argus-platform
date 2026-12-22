// The diagrams about running it: telemetry, Terraform, credentials, and what the edge does beside serving pages.
package main

import "github.com/gstamatakis95/argus-core/tools/draw"

// telemetry shows how numbers reach Datadog.
func telemetry() *canvas {
	c := draw.New(960, 330, "Where the numbers in Datadog come from")
	c.Area(30, 30, 520, 270, "Sources")
	for i, t := range [][2]string{
		{"Our programs", "requests, jobs, answers, cost of each model call"},
		{"The browser", "what people see, with typed text hidden"},
		{"The edge Worker", "blocked and slowed-down requests"},
		{"AWS and Cloudflare", "their own health numbers"},
	} {
		y := 68 + float64(i)*57
		c.Shape(50, y, 480, 48, draw.Agent, t[0])
		c.Text(66, y+30, draw.Strong, t[0])
		c.Text(230, y+30, draw.Body, t[1])
	}
	d := c.Box(640, 60, 290, 90, draw.Store, "Datadog", "seven dashboards, alerts, one place to look")
	c.Box(640, 210, 290, 90, draw.Plain, "Not in our own numbers",
		"prompts, answers, questions, names or addresses")
	c.Across("", pt{X: 550, Y: 105}, d.X)
	return c
}

// stacks shows the Terraform stacks and the order they are applied in.
func stacks() *canvas {
	c := draw.New(960, 330, "The Terraform stacks, in the order they are applied")
	for i, t := range []struct {
		name, text string
		tone       draw.Tone
	}{
		{"1. org", "accounts and limits", draw.People},
		{"2. bootstrap", "state bucket, roles for CI", draw.People},
		{"3. aws", "network, machine, database, search", draw.Agent},
		{"4. cloudflare", "login, tunnel, storage", draw.Agent},
		{"5. datadog", "dashboards, monitors", draw.Agent},
	} {
		x := 30 + float64(i)*184
		c.Box(x, 40, 164, 100, t.tone, t.name, t.text)
		if i > 0 {
			c.Across("", pt{X: x - 20, Y: 90}, x)
		}
	}
	c.Box(30, 200, 348, 100, draw.People, "The owner, once, by hand",
		"These two create the accounts and roles that CI needs.")
	c.Box(398, 200, 532, 100, draw.Agent, "GitHub Actions, from then on",
		"A pull request shows the plan. After the merge, the owner approves the apply.")
	c.Down("", pt{X: 204, Y: 200}, 140)
	c.Down("", pt{X: 664, Y: 200}, 140)
	return c
}

// deployment shows what one run of the deploy workflow does.
func deployment() *canvas {
	c := draw.New(960, 330, "One deploy: what happens after a person starts it")
	for i, t := range []struct {
		name, text string
		tone       draw.Tone
	}{
		{"1. Approve", "a person starts it and says yes", draw.People},
		{"2. Build", "two programs and the chart, for this commit", draw.Agent},
		{"3. Install", "on our machine, database first", draw.Agent},
		{"4. Publish", "the edge, with its secrets", draw.Agent},
		{"5. Check", "from outside, as a stranger", draw.Agent},
	} {
		x := 30 + float64(i)*184
		c.Box(x, 40, 164, 110, t.tone, t.name, t.text)
		if i > 0 {
			c.Across("", pt{X: x - 20, Y: 95}, x)
		}
	}
	c.Box(30, 210, 348, 90, draw.Plain, "Nothing else starts it",
		"No merge, no push and no timer changes the cloud.")
	c.Box(398, 210, 532, 90, draw.Store, "It only counts as done when",
		"a stranger is refused, and a machine with a token gets an answer from our machine.")
	return c
}

// frontDoor shows who gets past the login in front of dev.
func frontDoor() *canvas {
	c := draw.New(960, 350, "Who gets in, and how often that is checked")
	c.Area(30, 30, 250, 290, "Someone opens the address")
	people := c.Box(50, 72, 210, 66, draw.People, "A person we know", "signs in first")
	machine := c.Box(50, 154, 210, 66, draw.Agent, "A machine", "sends a token")
	other := c.Box(50, 236, 210, 66, draw.Quiet, "Anyone else", "")
	login := c.Box(360, 72, 160, 148, draw.Plain, "The login", "Cloudflare Access, in front of every page")
	edge := c.Box(580, 72, 150, 148, draw.Plain, "The edge", "checks the login again, then signs the request")
	app := c.Box(790, 72, 140, 148, draw.Store, "Our machine", "refuses anything the edge did not sign")
	no := c.Box(360, 236, 370, 66, draw.Quiet, "Refused", "only the health check answers")
	c.Across("", people.Right(0), login.X)
	c.Across("", machine.Right(0), login.X)
	c.Across("", other.Right(0), no.X)
	c.Across("", login.Right(0), edge.X)
	c.Across("", edge.Right(0), app.X)
	return c
}

// credentials shows who can reach the cloud accounts, and with what.
func credentials() *canvas {
	c := draw.New(960, 350, "Who can change what, and how they prove who they are")
	for i, r := range []struct {
		who, how, may string
		tone          draw.Tone
	}{
		{"The owner", "password and passkey", "Anything", draw.People},
		{"GitHub, on a pull request", "a token that lasts minutes", "Look, and show a plan", draw.Agent},
		{"GitHub, after approval", "a token that lasts minutes", "Apply, inside fixed limits", draw.Agent},
		{"A coding agent", "one hour, approved by the owner", "Look, but not at secrets", draw.Agent},
	} {
		y := 30 + float64(i)*68
		c.Box(30, y, 270, 58, r.tone, r.who)
		c.Box(390, y, 250, 58, draw.Plain, r.how)
		c.Box(700, y, 230, 58, draw.Store, r.may)
		c.Across("", pt{X: 300, Y: y + 29}, 390)
		c.Across("", pt{X: 640, Y: y + 29}, 700)
	}
	c.Text(30, 330, draw.Body, "There are no long-lived AWS keys anywhere. All other secrets are kept in 1Password.")
	return c
}

// organization shows the AWS accounts and what holds each of them back.
func organization() *canvas {
	c := draw.New(960, 340, "The AWS organisation: one account to manage, one to run in")
	c.Area(30, 30, 900, 280, "The AWS organisation")
	c.Box(50, 72, 270, 104, draw.People, "Management account",
		"Billing, sign-in and the audit trail. Nothing runs here.")
	c.Area(350, 60, 560, 230, "Workloads, inside fixed limits")
	c.Box(370, 100, 250, 76, draw.Store, "argus-dev", "everything runs here today")
	c.Box(640, 100, 250, 76, draw.Quiet, "argus-prod", "later")
	c.Box(370, 196, 520, 80, draw.Plain, "The limits",

		"No permanent users or keys, allowed regions only, and the audit trail cannot be stopped.")
	c.Box(50, 196, 270, 80, draw.Quiet, "Suspended", "for closed accounts, denies everything")
	return c
}

// wikiTap shows how a burst of live edits becomes one job.
func wikiTap() *canvas {
	c := draw.New(960, 250, "A burst of edits to one page becomes one job")
	a := c.Box(30, 60, 200, 90, draw.Source, "Wikipedia's live edits", "a stream that never ends")
	b := c.Box(290, 60, 190, 90, draw.Plain, "The tap", "keeps the pages we follow")
	d := c.Box(540, 60, 190, 90, draw.Plain, "One timer per page", "waits 15 minutes for the edits to settle")
	e := c.Box(790, 60, 140, 90, draw.Store, "One job", "in Postgres")
	c.Across("", a.Right(0), b.X)
	c.Across("", b.Right(0), d.X)
	c.Across("", d.Right(0), e.X)
	c.Text(30, 206, draw.Body,
		"An edit seen twice adds nothing. After a crash the tap goes on where it stopped.")
	return c
}

// pullRequest shows what Datadog adds to a pull request.
func pullRequest() *canvas {
	c := draw.New(960, 330, "What Datadog adds to a pull request")
	pr := c.Box(30, 125, 180, 80, draw.People, "A pull request", "opened or pushed")
	c.Area(270, 20, 300, 180, "Datadog's own scans")
	c.Box(286, 58, 268, 58, draw.Agent, "Code and secrets", "security holes, leaked keys")
	c.Box(286, 128, 268, 58, draw.Agent, "Dependencies", "known holes, bad licences")
	c.Area(270, 212, 300, 106, "GitHub Actions")
	c.Box(286, 246, 268, 60, draw.Agent, "Tests and coverage", "what failed, what is flaky")
	c.Across("", pr.Right(-15), 270)
	c.Arrow("", pr.Bottom(0), pt{X: 120, Y: 265}, pt{X: 270, Y: 265})
	dd := c.Box(630, 40, 300, 80, draw.Plain, "Datadog", "The results, over time")
	notes := c.Box(630, 200, 300, 90, draw.Source, "Comments on the pull request",
		"On the lines themselves, and one summary")
	c.Across("", pt{X: 570, Y: 80}, dd.X)
	c.Arrow("", pt{X: 570, Y: 265}, pt{X: 600, Y: 265}, pt{X: 600, Y: 102}, pt{X: 630, Y: 102})
	c.Down("", dd.Bottom(0), notes.Y)
	return c
}
