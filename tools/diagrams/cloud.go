// The diagrams about running it: telemetry, Terraform, credentials, and what the edge does beside serving pages.
package main

import "github.com/gstamatakis95/argus-knowledge-base/tools/draw"

// sources are where the numbers come from.
var sources = [][2]string{
	{"Our programs", "requests, jobs, answers, cost of the models"},
	{"The browser", "what people see, with typed text hidden"},
	{"The edge Worker", "blocked and slowed-down requests"},
	{"AWS and Cloudflare", "their own health numbers"},
}

// telemetry shows how numbers reach Datadog.
func telemetry() *canvas {
	c := draw.New(960, 330, "Where the numbers in Datadog come from")
	c.Area(30, 30, 520, 270, "Sources")
	for i, t := range sources {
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

// stackList are the Terraform stacks in the order they are applied.
var stackList = []struct {
	name, text string
	tone       draw.Tone
}{
	{"1. org", "accounts and limits", draw.People},
	{"2. bootstrap", "state bucket, roles for CI", draw.People},
	{"3. aws", "network, machine, database, search", draw.Agent},
	{"4. cloudflare", "login, tunnel, storage", draw.Agent},
	{"5. datadog", "dashboards, monitors", draw.Agent},
}

// stacks shows the Terraform stacks and the order they are applied in.
func stacks() *canvas {
	c := draw.New(960, 330, "The Terraform stacks, in the order they are applied")
	for i, t := range stackList {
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

// deploySteps are the steps of one deploy.
var deploySteps = []struct {
	name, text string
	tone       draw.Tone
}{
	{"1. Approve", "a person starts it and says yes", draw.People},
	{"2. Build", "two programs and the chart, for this commit", draw.Agent},
	{"3. Install", "on our machine, database first", draw.Agent},
	{"4. Publish", "the edge, with its secrets", draw.Agent},
	{"5. Check", "from outside, as a stranger", draw.Agent},
}

// deployment shows what one run of the deploy workflow does.
func deployment() *canvas {
	c := draw.New(960, 330, "One deploy: what happens after a person starts it")
	for i, t := range deploySteps {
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

// identities are those who can reach the cloud accounts.
var identities = []struct {
	who, how, may string
	tone          draw.Tone
}{
	{"The owner", "password and passkey", "Anything", draw.People},
	{"GitHub, on a pull request", "a token that lasts minutes", "Look, and show a plan", draw.Agent},
	{"GitHub, after approval", "a token that lasts minutes", "Apply, inside fixed limits", draw.Agent},
	{"A coding agent", "one hour, approved by the owner", "Look, but not at secrets", draw.Agent},
}

// credentials shows who can reach the cloud accounts, and with what.
func credentials() *canvas {
	c := draw.New(960, 350, "Who can change what, and how they prove who they are")
	for i, r := range identities {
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

// telemetryPhone is telemetry for a phone.
func telemetryPhone(p *phone) {
	p.Area("Sources", func() {
		for _, s := range sources {
			p.Box(draw.Agent, s[0], s[1])
		}
	})
	p.Down("")
	p.Box(draw.Store, "Datadog", "seven dashboards, alerts, one place to look")
	p.Box(draw.Plain, "Not in our own numbers", "prompts, answers, questions, names or addresses")
}

// stacksPhone is stacks for a phone.
func stacksPhone(p *phone) {
	p.Area("The owner, once, by hand", func() {
		stackColumn(p, 0, 2)
		p.Say(draw.Body, "These two create the accounts and roles that CI needs.")
	})
	p.Down("")
	p.Area("GitHub Actions, from then on", func() {
		stackColumn(p, 2, len(stackList))
		p.Say(draw.Body, "A pull request shows the plan. After the merge, the owner approves the apply.")
	})
}

// stackColumn draws some of the stacks under each other.
func stackColumn(p *phone, from, to int) {
	for i, s := range stackList[from:to] {
		if i > 0 {
			p.Down("")
		}
		p.Box(s.tone, s.name, s.text)
	}
}

// deploymentPhone is deployment for a phone.
func deploymentPhone(p *phone) {
	for i, s := range deploySteps {
		if i > 0 {
			p.Down("")
		}
		p.Box(s.tone, s.name, s.text)
	}
	p.Skip()
	p.Box(draw.Plain, "Nothing else starts it", "No merge, no push and no timer changes the cloud.")
	p.Box(draw.Store, "It only counts as done when",
		"a stranger is refused, and a machine with a token gets an answer from our machine.")
}

// frontDoorPhone is frontDoor for a phone.
func frontDoorPhone(p *phone) {
	p.Area("Someone opens the address", func() {
		p.Box(draw.People, "A person we know", "signs in first")
		p.Box(draw.Agent, "A machine", "sends a token")
	})
	p.Down("")
	p.Box(draw.Plain, "The login", "Cloudflare Access, in front of every page")
	p.Down("")
	p.Box(draw.Plain, "The edge", "checks the login again, then signs the request")
	p.Down("")
	p.Box(draw.Store, "Our machine", "refuses anything the edge did not sign")
	p.Skip()
	p.Box(draw.Quiet, "Anyone else")
	p.Down("")
	p.Box(draw.Quiet, "Refused", "only the health check answers")
}

// credentialsPhone is credentials for a phone.
func credentialsPhone(p *phone) {
	for _, r := range identities {
		p.Card(r.tone, r.who, [2]string{"Shows", r.how}, [2]string{"May", r.may})
	}
	p.Say(draw.Body, "There are no long-lived AWS keys anywhere. All other secrets are kept in 1Password.")
}

// organizationPhone is organization for a phone.
func organizationPhone(p *phone) {
	p.Area("The AWS organisation", func() {
		p.Box(draw.People, "Management account", "Billing, sign-in and the audit trail. Nothing runs here.")
		p.Area("Workloads, inside fixed limits", func() {
			p.Box(draw.Store, "argus-dev", "everything runs here today")
			p.Box(draw.Quiet, "argus-prod", "later")
			p.Box(draw.Plain, "The limits",
				"No permanent users or keys, allowed regions only, and the audit trail cannot be stopped.")
		})
		p.Box(draw.Quiet, "Suspended", "for closed accounts, denies everything")
	})
}

// wikiTapPhone is wikiTap for a phone.
func wikiTapPhone(p *phone) {
	p.Box(draw.Source, "Wikipedia's live edits", "a stream that never ends")
	p.Down("")
	p.Box(draw.Plain, "The tap", "keeps the pages we follow")
	p.Down("")
	p.Box(draw.Plain, "One timer per page", "waits 15 minutes for the edits to settle")
	p.Down("")
	p.Box(draw.Store, "One job", "in Postgres")
	p.Say(draw.Body, "An edit seen twice adds nothing. After a crash the tap goes on where it stopped.")
}

// pullRequestPhone is pullRequest for a phone.
func pullRequestPhone(p *phone) {
	p.Box(draw.People, "A pull request", "opened or pushed")
	p.Down("")
	p.Area("Datadog's own scans", func() {
		p.Box(draw.Agent, "Code and secrets", "security holes, leaked keys")
		p.Box(draw.Agent, "Dependencies", "known holes, bad licences")
	})
	p.Area("GitHub Actions", func() {
		p.Box(draw.Agent, "Tests and coverage", "what failed, what is flaky")
	})
	p.Down("")
	p.Box(draw.Plain, "Datadog", "The results, over time")
	p.Down("")
	p.Box(draw.Source, "Comments on the pull request", "On the lines themselves, and one summary")
}

// network shows what can be reached from where. Nothing in AWS has a door to the outside.
func network() *canvas {
	c := draw.New(960, 380, "The network: requests come in through a tunnel that our machine opens itself")
	out := c.Box(30, 146, 150, 88, draw.People, "Everyone", "on the internet")
	edge := c.Box(230, 142, 190, 96, draw.Plain, "Cloudflare", "login, limits, a signature on each request")
	c.Area(470, 30, 460, 320, "Our private network in AWS")
	node := c.Box(490, 130, 200, 120, draw.Agent, "Our machine",
		"opens the tunnel itself, accepts no connections from outside")
	db := c.Box(750, 72, 160, 72, draw.Store, "Postgres", "no public address")
	index := c.Box(750, 154, 160, 72, draw.Store, "OpenSearch", "no public address")
	links := c.Box(750, 236, 160, 96, draw.Store, "AWS services", "files, secrets and images, by private links")
	c.Across("", out.Right(0), edge.X)
	c.Across("", edge.Right(0), node.X)
	for _, b := range []draw.Rect{db, index, links} {
		c.Arrow("", node.Right(0), pt{X: 720, Y: 190}, pt{X: 720, Y: b.Y + b.H/2}, b.Left(0))
	}
	return c
}

// networkPhone is network for a phone.
func networkPhone(p *phone) {
	p.Box(draw.People, "Everyone", "on the internet")
	p.Down("")
	p.Box(draw.Plain, "Cloudflare", "login, limits, a signature on each request")
	p.Down("through the tunnel")
	p.Area("Our private network in AWS", func() {
		p.Box(draw.Agent, "Our machine", "opens the tunnel itself, accepts no connections from outside")
		p.Branch(func() {
			p.Box(draw.Store, "Postgres", "no public address")
			p.Box(draw.Store, "OpenSearch", "no public address")
			p.Box(draw.Store, "AWS services", "files, secrets and images, by private links")
		})
	})
}

// copies are the places a secret is copied to, and who reads it there.
var copies = [][3]string{
	{"GitHub secrets", "only what CI needs", "Terraform and the checks"},
	{"AWS Secrets Manager", "what the service needs", "The programs, at start"},
	{"Worker secrets", "what the edge needs", "The edge Worker"},
	{"A file git ignores", "for your laptop", "The local stack"},
}

// secrets follows a secret from the vault to the program that uses it.
func secrets() *canvas {
	c := draw.New(960, 350, "One original of every secret, and a copy only where it is used")
	vault := c.Box(30, 128, 220, 90, draw.People, "1Password", "the original of everything, vault argus")
	for i, s := range copies {
		y := 30 + float64(i)*76
		b := c.Box(330, y, 260, 64, draw.Store, s[0], s[1])
		c.Arrow("", vault.Right(0), pt{X: 290, Y: 173}, pt{X: 290, Y: y + 32}, b.Left(0))
		r := c.Box(670, y, 260, 64, draw.Agent, s[2])
		c.Across("", b.Right(0), r.X)
	}
	return c
}

// secretsPhone is secrets for a phone.
func secretsPhone(p *phone) {
	p.Box(draw.People, "1Password", "the original of everything, vault argus")
	p.Branch(func() {
		for _, s := range copies {
			p.Box(draw.Store, s[0], s[1], "Read by: "+s[2])
		}
	})
}

// alarm shows that a dashboard and its monitor read the same limit.
func alarm() *canvas {
	c := draw.New(960, 230, "One limit makes the dashboard red and raises the alert")
	metric := c.Box(30, 77, 190, 76, draw.Agent, "A number", "for example failed requests")
	limit := c.Box(330, 77, 170, 76, draw.Store, "Its limit", "written once, in Terraform")
	board := c.Box(560, 30, 170, 70, draw.Plain, "The dashboard", "the number turns red")
	monitor := c.Box(560, 130, 170, 70, draw.Plain, "The monitor", "raises an alert")
	you := c.Box(790, 67, 140, 96, draw.People, "You", "open the dashboard the alert is about")
	c.Across("compared with", metric.Right(0), limit.X)
	for _, b := range []draw.Rect{board, monitor} {
		mid := b.Y + b.H/2
		c.Arrow("", limit.Right(0), pt{X: 530, Y: 115}, pt{X: 530, Y: mid}, b.Left(0))
		c.Arrow("", b.Right(0), pt{X: 760, Y: mid}, pt{X: 760, Y: 115}, you.Left(0))
	}
	return c
}

// alarmPhone is alarm for a phone.
func alarmPhone(p *phone) {
	p.Box(draw.Agent, "A number", "for example failed requests")
	p.Down("compared with")
	p.Box(draw.Store, "Its limit", "written once, in Terraform")
	p.Branch(func() {
		p.Box(draw.Plain, "The dashboard", "the number turns red")
		p.Box(draw.Plain, "The monitor", "raises an alert")
	})
	p.Down("")
	p.Box(draw.People, "You", "open the dashboard the alert is about")
}

// modelGateway shows which model calls pass Datadog AI Gateway, and which do not.
func modelGateway() *canvas {
	c := draw.New(960, 350, "The platform's model calls pass two sets of limits, a customer's key goes straight")
	argus := c.Box(30, 60, 220, 110, draw.Agent, "argus on the platform", "its own budget comes first,",
		"and it is exact")
	gateway := c.Box(370, 60, 230, 110, draw.Plain, "Datadog AI Gateway", "holds the keys,",
		"a budget for each month,", "a limit for each minute")
	router := c.Box(710, 30, 220, 76, draw.Store, "OpenRouter", "asked first")
	claude := c.Box(710, 130, 220, 76, draw.Store, "Anthropic", "when OpenRouter is down")
	c.Across("one token", argus.Right(0), gateway.X)
	c.Arrow("", gateway.Right(0), pt{X: 655, Y: 115}, pt{X: 655, Y: 68}, router.Left(0))
	c.Arrow("", gateway.Right(0), pt{X: 655, Y: 115}, pt{X: 655, Y: 168}, claude.Left(0))
	direct := c.Box(30, 246, 220, 76, draw.People, "A customer's own key", "and argus-knowledge-base by itself")
	own := c.Box(710, 246, 220, 76, draw.Store, "Their provider", "no Datadog in between")
	c.Across("straight to the provider", direct.Right(0), own.X)
	return c
}

// modelGatewayPhone is the same for a phone.
func modelGatewayPhone(p *phone) {
	p.Box(draw.Agent, "argus on the platform", "its own budget comes first, and it is exact")
	p.Down("one token")
	p.Box(draw.Plain, "Datadog AI Gateway", "holds the keys, a budget for each month, a limit for each minute")
	p.Branch(func() {
		p.Box(draw.Store, "OpenRouter", "asked first")
		p.Box(draw.Store, "Anthropic", "when OpenRouter is down")
	})
	p.Skip()
	p.Box(draw.People, "A customer's own key", "and argus-knowledge-base by itself")
	p.Down("straight to the provider")
	p.Box(draw.Store, "Their provider", "no Datadog in between")
}

// watched is what the Agent asks on the server, and the questions each answers.
var watched = [][3]string{
	{"Kubernetes", "asked for its state", "Which pods run, what changed, is it set up safely?"},
	{"Images and processes", "read where they lie", "Any known vulnerability? What else runs here?"},
	{"The kernel", "seen as it happens", "Who talks to whom, what answers HTTP, what is strange?"},
}

// kubernetes shows what the Datadog Agent looks at on the server.
func kubernetes() *canvas {
	c := draw.New(960, 310, "The Datadog Agent on the server asks three sources, and each answers other questions")
	agent := c.Box(30, 103, 200, 90, draw.People, "The Agent", "watches, and changes nothing")
	for i, w := range watched {
		y := 30 + float64(i)*84
		b := c.Box(310, y, 250, 68, draw.Store, w[0], w[1])
		c.Arrow("", agent.Right(0), pt{X: 270, Y: 148}, pt{X: 270, Y: y + 34}, b.Left(0))
		r := c.Box(630, y, 300, 68, draw.Agent, w[2])
		c.Across("", b.Right(0), r.X)
	}
	return c
}

// kubernetesPhone is kubernetes for a phone.
func kubernetesPhone(p *phone) {
	p.Box(draw.People, "The Agent", "watches, and changes nothing")
	p.Branch(func() {
		for _, w := range watched {
			p.Box(draw.Store, w[0], w[1], w[2])
		}
	})
}
