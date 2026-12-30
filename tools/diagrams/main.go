// Command diagrams draws every diagram in docs/diagrams. Run it after changing a drawing, and with -check in CI.
//
// A diagram is two functions: the wide one places things by hand on a canvas 960 wide, and the one for a phone writes
// the same content from top to bottom. The look, the layout check and what each colour means come from the package
// tools/draw of argus-knowledge-base.
package main

import (
	"github.com/gstamatakis95/argus-knowledge-base/tools/draw"
)

// Short names for what every drawing uses.
type (
	canvas = draw.Canvas
	phone  = draw.Phone
	pt     = draw.Point
)

// book lists every diagram by file name.
var book = draw.Book{
	"overview":        {Wide: overview, Phone: overviewPhone},
	"service-adds":    {Wide: serviceAdds, Phone: serviceAddsPhone},
	"two-repos":       {Wide: twoRepos, Phone: twoReposPhone},
	"one-request":     {Wide: oneRequest, Phone: oneRequestPhone},
	"write-to-search": {Wide: writeToSearch, Phone: writeToSearchPhone},
	"local-and-cloud": {Wide: localAndCloud, Phone: localAndCloudPhone},
	"upload":          {Wide: upload, Phone: uploadPhone},
	"fair-queue":      {Wide: fairQueue, Phone: fairQueuePhone},
	"sign-in":         {Wide: signIn, Phone: signInPhone},
	"two-engines":     {Wide: twoEngines, Phone: twoEnginesPhone},
	"who-asks":        {Wide: whoAsks, Phone: whoAsksPhone},
	"telemetry":       {Wide: telemetry, Phone: telemetryPhone},
	"dashboards":      {Wide: dashboards, Phone: dashboardsPhone},
	"stacks":          {Wide: stacks, Phone: stacksPhone},
	"deployment":      {Wide: deployment, Phone: deploymentPhone},
	"new-core":        {Wide: newCore, Phone: newCorePhone},
	"front-door":      {Wide: frontDoor, Phone: frontDoorPhone},
	"credentials":     {Wide: credentials, Phone: credentialsPhone},
	"organization":    {Wide: organization, Phone: organizationPhone},
	"network":         {Wide: network, Phone: networkPhone},
	"secrets":         {Wide: secrets, Phone: secretsPhone},
	"kubernetes":      {Wide: kubernetes, Phone: kubernetesPhone},
	"alarm":           {Wide: alarm, Phone: alarmPhone},
	"checks":          {Wide: checks, Phone: checksPhone},
	"wiki-tap":        {Wide: wikiTap, Phone: wikiTapPhone},
	"follow-ups":      {Wide: followUps, Phone: followUpsPhone},
	"proposal-life":   {Wide: proposalLife, Phone: proposalLifePhone},
	"model-gateway":   {Wide: modelGateway, Phone: modelGatewayPhone},
	"pull-request":    {Wide: pullRequest, Phone: pullRequestPhone},
}

// main draws the book.
func main() { book.Main("docs/diagrams", ".") }

// The diagrams about people: how somebody signs in, who a request is from, and how two engines decide about a right.

// signInSteps are the steps of a sign-in with Google.
var signInSteps = []struct {
	title, detail string
	tone          draw.Tone
}{
	{"Argus", "sends the browser to Cognito", draw.Plain},
	{"Cognito", "asks Google who it is", draw.Quiet},
	{"Argus", "checks what comes back, and starts a session", draw.Plain},
	{"The workspace", "opens, or an invite waits there", draw.People},
}

// signIn follows a sign-in from the button to the workspace.
func signIn() *canvas {
	c := draw.New(960, 220, "Signing in with Google, from the button to the workspace")
	for i, s := range signInSteps {
		x := 30 + float64(i)*236
		c.Box(x, 40, 192, 104, s.tone, s.title, s.detail)
		if i > 0 {
			c.Across("", pt{X: x - 44, Y: 92}, x)
		}
	}
	c.Text(30, 190, draw.Small, "The browser keeps a session of Argus. It never holds a token of Google or Cognito.")
	return c
}

// signInPhone is signIn for a phone.
func signInPhone(p *phone) {
	for i, s := range signInSteps {
		if i > 0 {
			p.Down("")
		}
		p.Box(s.tone, s.title, s.detail)
	}
	p.Say(draw.Small, "The browser keeps a session of Argus. It never holds a token of Google or Cognito.")
}

// callers are the kinds of request, by what they carry.
var callers = []struct {
	proof, detail, who, name, may, how string
	tone                               draw.Tone
}{
	{"A sign-in", "a session or an access token", "That person or agent", "whatever name it gives",
		"What their roles allow", "and nothing else", draw.People},
	{"The API token", "of the app or of the edge", "Whoever runs Argus", "it says whom it acts for",
		"Everything", "as a script of ours needs", draw.Agent},
	{"Neither, no sign-in set up", "a browser through the edge", "Whoever runs Argus", "it says whom it acts for",
		"Everything", "until sign-in is set up", draw.Quiet},
	{"Neither, sign-in set up", "a browser through the edge", "Nobody", "", "Nothing",
		"it is asked to sign in", draw.Quiet},
}

// whoAsks shows what a request carries, who it is from and what it may do.
func whoAsks() *canvas {
	c := draw.New(960, 440, "What a request carries, and what it may do")
	c.Text(30, 34, draw.Heading, "It carries")
	c.Text(360, 34, draw.Heading, "So it is from")
	c.Text(690, 34, draw.Heading, "It may do")
	for i, r := range callers {
		y := 54 + float64(i)*92
		a := c.Box(30, y, 240, 74, r.tone, r.proof, r.detail)
		b := c.Box(360, y, 240, 74, r.tone, r.who, r.name)
		d := c.Box(690, y, 240, 74, draw.Store, r.may, r.how)
		c.Across("", a.Right(0), b.X)
		c.Across("", b.Right(0), d.X)
	}
	return c
}

// whoAsksPhone is whoAsks for a phone.
func whoAsksPhone(p *phone) {
	p.Say(draw.Small, "What a request carries, so who it is from, and what it may do")
	for _, r := range callers {
		from := r.who
		if r.name != "" {
			from += ", " + r.name
		}
		p.Card(r.tone, r.proof, [2]string{"It is", r.detail}, [2]string{"From", from},
			[2]string{"May do", r.may + ", " + r.how})
	}
}

// twoEngines shows how Cedar and Verified Permissions decide together.
func twoEngines() *canvas {
	c := draw.New(960, 310, "Two engines answer the same question, and both have to say yes")
	core := c.Box(30, 105, 200, 100, draw.Plain, "argus-knowledge-base asks", "may this person do this here?")
	local := c.Box(310, 40, 270, 86, draw.Agent, "Cedar, in the app", "reads the roles in Postgres")
	cloud := c.Box(310, 184, 270, 86, draw.Agent, "Verified Permissions", "reads its copy of the roles")
	c.Box(670, 105, 260, 100, draw.Store, "Yes, if both say yes", "when they disagree it is no, and an alert")
	c.Arrow("", core.Right(0), pt{X: 270, Y: 155}, pt{X: 270, Y: 83}, local.Left(0))
	c.Arrow("", core.Right(0), pt{X: 270, Y: 155}, pt{X: 270, Y: 227}, cloud.Left(0))
	c.Arrow("", local.Right(0), pt{X: 625, Y: 83}, pt{X: 625, Y: 135}, pt{X: 670, Y: 135})
	c.Arrow("", cloud.Right(0), pt{X: 625, Y: 227}, pt{X: 625, Y: 175}, pt{X: 670, Y: 175})
	return c
}

// twoEnginesPhone is twoEngines for a phone.
func twoEnginesPhone(p *phone) {
	p.Box(draw.Plain, "argus-knowledge-base asks", "may this person do this here?")
	p.Branch(func() {
		p.Box(draw.Agent, "Cedar, in the app", "reads the roles in Postgres")
		p.Box(draw.Agent, "Verified Permissions", "reads its copy of the roles")
	})
	p.Down("")
	p.Box(draw.Store, "Yes, if both say yes", "when they disagree it is no, and an alert")
}

// The diagrams about running it: telemetry, Terraform, credentials, and what the edge does beside serving pages.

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

// The diagrams of examples/temper.

// followUps shows the parts of the demo, and what is there without Temper.
func followUps() *canvas {
	c := draw.New(960, 520, "The follow-up demo: argus knows, an agent proposes, a person decides")
	argus := c.Box(30, 40, 270, 96, draw.Store, "argus", "what customers said,", "as facts with quotes")
	agent := c.Box(345, 40, 270, 96, draw.Agent, "The agent", "reads argus over MCP, proposes",
		"tasks, makes approved ones")
	tasks := c.Box(660, 40, 270, 96, draw.Store, "Tasks", "one for each proposal", "that was approved")
	c.Across("", argus.Right(0), agent.X)
	c.Across("", agent.Right(0), tasks.X)
	page := c.Box(30, 210, 270, 80, draw.People, "People", "approve or reject on a page")
	c.Box(345, 210, 585, 80, draw.Plain, "Proposals, a Go interface", "propose, move, list, history")
	c.Down("asks before every step", pt{X: 480, Y: 136}, 210)
	c.Across("", page.Right(0), 345)
	c.Box(345, 370, 280, 96, draw.Store, "In memory", "the default, needs no server")
	c.Box(650, 370, 280, 96, draw.Store, "On Temper", "optional, with proven rules,", "and it survives a crash")
	c.Down("", pt{X: 485, Y: 290}, 370)
	c.Dashed("only with -temper", pt{X: 790, Y: 290}, pt{X: 790, Y: 370})
	c.Text(30, 500, draw.Body, "One test holds both versions to the same rules. argus does not know about any of this.")
	return c
}

// followUpsPhone is the same for a phone.
func followUpsPhone(p *phone) {
	p.Box(draw.Store, "argus", "what customers said, as facts with quotes")
	p.Down("")
	p.Box(draw.Agent, "The agent", "reads argus over MCP, proposes tasks, makes approved ones")
	p.Down("")
	p.Box(draw.Store, "Tasks", "one for each proposal that was approved")
	p.Skip()
	p.Box(draw.People, "People", "approve or reject on a page")
	p.Down("")
	p.Box(draw.Plain, "Proposals, a Go interface", "propose, move, list, history")
	p.Say(draw.Small, "The agent asks before every step.")
	p.Down("")
	p.Box(draw.Store, "In memory", "the default, needs no server")
	p.Maybe("only with -temper")
	p.Box(draw.Store, "On Temper", "optional, with proven rules, and it survives a crash")
	p.Say(draw.Body, "One test holds both versions to the same rules. argus does not know about any of this.")
}

// proposalLife shows the phases of a proposal.
func proposalLife() *canvas {
	c := draw.New(960, 420, "A proposal: no task without a yes, and one yes for each try")
	proposed := c.Box(30, 60, 180, 80, draw.Agent, "Proposed", "by the agent")
	approved := c.Box(270, 60, 180, 80, draw.People, "Approved", "by a reviewer")
	acting := c.Box(510, 60, 180, 80, draw.Agent, "Acting", "the fact still holds")
	done := c.Box(750, 60, 180, 80, draw.Store, "Done", "the task is there")
	c.Across("", proposed.Right(0), approved.X)
	c.Across("", approved.Right(0), acting.X)
	c.Across("", acting.Right(0), done.X)
	c.Box(30, 230, 180, 80, draw.Quiet, "Rejected or expired", "after seven days")
	c.Box(270, 230, 180, 80, draw.Quiet, "Outdated", "the fact changed")
	c.Box(510, 230, 180, 80, draw.Quiet, "Failed or unsure", "silent for five minutes")
	c.Dashed("", pt{X: 120, Y: 140}, pt{X: 120, Y: 230})
	c.Dashed("", pt{X: 360, Y: 140}, pt{X: 360, Y: 230})
	c.Dashed("", pt{X: 600, Y: 140}, pt{X: 600, Y: 230})
	c.Text(30, 356, draw.Body, "A failed or unsure task needs a new yes before the agent tries again.")
	c.Text(30, 386, draw.Body, "The person whose agent asked can never be the one who approves.")
	return c
}

// proposalLifePhone is the same for a phone.
func proposalLifePhone(p *phone) {
	p.Box(draw.Agent, "Proposed", "by the agent")
	p.Down("")
	p.Box(draw.People, "Approved", "by a reviewer")
	p.Down("")
	p.Box(draw.Agent, "Acting", "the fact still holds")
	p.Down("")
	p.Box(draw.Store, "Done", "the task is there")
	p.Skip()
	p.Say(draw.Small, "Or it ends in another way:")
	p.Box(draw.Quiet, "Rejected or expired", "after seven days")
	p.Box(draw.Quiet, "Outdated", "the fact changed")
	p.Box(draw.Quiet, "Failed or unsure", "silent for five minutes")
	p.Say(draw.Body, "A failed or unsure task needs a new yes before the agent tries again.")
	p.Say(draw.Body, "The person whose agent asked can never be the one who approves.")
}

// The diagram of what the service adds to Argus.

// addTeams are three teams that share the service.
var addTeams = []string{"Sales", "Support", "A customer"}

// addParts are what the service puts between the teams and Argus.
var addParts = [][2]string{
	{"Sign-in and rights", "checked twice"},
	{"Walls", "kept by the database"},
	{"Fair turns", "for every team"},
	{"Limits on cost", "for each run"},
	{"A watchful eye", "dashboards and alerts"},
}

// addBase is everything that comes from core.
var addBase = [2]string{
	"Everything Argus can do",
	"Read, build, ask, look back in time, review, automate, and open to your agents",
}

// serviceAdds shows the teams on top, what the service adds, and Argus below.
func serviceAdds() *canvas {
	c := draw.New(960, 440, "What the service adds to Argus")
	for i, team := range addTeams {
		b := c.Box(30+float64(i)*310, 30, 280, 64, draw.People, team, "a workspace of its own")
		c.Down("", b.Bottom(0), 140)
	}
	c.Area(30, 140, 900, 146, "The service adds")
	for i, s := range addParts {
		c.Box(46+float64(i)*176, 182, 164, 88, draw.Agent, s[0], s[1])
	}
	c.Down("", pt{X: 480, Y: 286}, 332)
	c.Box(30, 332, 900, 76, draw.Store, addBase[0], addBase[1])
	return c
}

// serviceAddsPhone is the same for a phone.
func serviceAddsPhone(p *phone) {
	for _, team := range addTeams {
		p.Box(draw.People, team, "a workspace of its own")
	}
	p.Down("")
	p.Area("The service adds", func() {
		for _, s := range addParts {
			p.Box(draw.Agent, s[0], s[1])
		}
	})
	p.Down("")
	p.Box(draw.Store, addBase[0], addBase[1])
}

// The diagrams about how the service runs: what is where, and what happens to a request, a write and an upload.

// programs are the parts of the service that run as programs.
var programs = [][2]string{
	{"serve", "answers every request"},
	{"worker", "reads files, runs the agents"},
	{"relay", "keeps search up to date"},
}

// dataStores are where the data is.
var dataStores = [][2]string{
	{"Postgres", "the truth, and the job queue"},
	{"S3", "uploaded files"},
	{"OpenSearch", "finds words and meanings"},
}

// overview is the whole service on one page.
func overview() *canvas {
	c := draw.New(960, 640, "The whole service: Cloudflare in front, one Go program, and data in AWS")
	c.Box(30, 30, 435, 60, draw.People, "People", "in the browser")
	c.Box(495, 30, 435, 60, draw.Plain, "Programs and agents", "Connect, gRPC and MCP")
	c.Area(30, 124, 900, 104, "Cloudflare")
	c.Box(50, 156, 860, 60, draw.Plain, "Edge Worker",
		"serves the web UI, asks writes for a token or a sign-in, limits the rate")
	c.Down("", pt{X: 247, Y: 90}, 124)
	c.Down("", pt{X: 712, Y: 90}, 124)
	c.Area(30, 268, 900, 150, "One Go program, argus-platform, started in three roles")
	for i, t := range programs {
		c.Box(50+float64(i)*291, 312, 278, 84, draw.Agent, t[0], t[1])
	}
	c.Down("through a private tunnel", pt{X: 153, Y: 228}, 268)
	c.Area(30, 458, 900, 112, "Data in AWS")
	for i, t := range dataStores {
		c.Box(50+float64(i)*291, 496, 278, 60, draw.Store, t[0], t[1])
	}
	c.Down("", pt{X: 189, Y: 418}, 458)
	c.Down("", pt{X: 480, Y: 418}, 458)
	c.Down("", pt{X: 771, Y: 418}, 458)
	c.Text(30, 604, draw.Body, "Datadog sees all of it: traces, metrics, logs, model calls and browser sessions.")
	return c
}

// coreParts is what argus-knowledge-base holds.
var coreParts = []string{"Algorithms and reasoning", "The workbench", "People, teams, roles and workspaces",
	"The API and the agent tools", "Interfaces, each with a simple default"}

// platformParts is what argus-platform holds.
var platformParts = []string{"Sign-in with Google, Verified Permissions", "OpenSearch, S3, Bedrock and Datadog",
	"Edge Worker and local stack", "Terraform for everything in the cloud"}

// twoRepos shows what belongs to core and what belongs here.
func twoRepos() *canvas {
	c := draw.New(960, 330, "What is in argus-knowledge-base and what is in argus-platform")
	c.Area(30, 30, 400, 270, "argus-knowledge-base, the product")
	for i, t := range coreParts {
		c.Box(50, 66+float64(i)*46, 360, 38, draw.Agent, t)
	}
	c.Area(530, 30, 400, 270, "argus-platform, the service")
	for i, t := range platformParts {
		c.Box(550, 72+float64(i)*54, 360, 44, draw.Plain, t)
	}
	c.Across("builds on", pt{X: 530, Y: 165}, 430)
	return c
}

// requestChecks are the checks of a request, with the answer when one fails.
var requestChecks = []struct {
	name, text, no string
}{
	{"Edge", "Does a write carry a token? Is this caller too fast?", "401 or 429"},
	{"Who is it?", "A person or an agent that signed in, or whoever runs Argus.", "401"},
	{"May they?", "Their roles have to allow this action here.", "403"},
	{"The wall", "Postgres shows only rows of this workspace.", "no rows"},
}

// oneRequest shows the four checks between a caller and the data.
func oneRequest() *canvas {
	c := draw.New(960, 320, "The checks a request passes before it reaches any data")
	for i, s := range requestChecks {
		x := 30 + float64(i)*232
		tone := draw.Plain
		if i == 3 {
			tone = draw.Store
		}
		c.Box(x, 40, 204, 116, tone, s.name, s.text)
		c.Box(x, 220, 204, 40, draw.Quiet, s.no)
		c.Dashed("no", pt{X: x + 102, Y: 156}, pt{X: x + 102, Y: 220})
		if i > 0 {
			c.Across("", pt{X: x - 28, Y: 98}, x)
		}
	}
	c.Text(30, 294, draw.Small, "The last check works even if the code above it has a mistake.")
	return c
}

// writeToSearch shows how a write reaches the search index.
func writeToSearch() *canvas {
	c := draw.New(960, 250, "A write goes to Postgres, and the relay brings it to OpenSearch")
	a := c.Box(30, 40, 200, 84, draw.Agent, "A write", "from an agent or a person")
	p := c.Box(320, 40, 240, 84, draw.Store, "Postgres", "the row and its version, in one transaction")
	o := c.Box(700, 40, 230, 84, draw.Store, "OpenSearch", "a copy, made for searching")
	c.Across("", a.Right(0), p.X)
	c.Across("the relay", p.Right(0), o.X)
	c.Box(320, 170, 240, 50, draw.Plain, "Exact: read it here")
	c.Box(700, 170, 230, 50, draw.Plain, "A second behind")
	c.Down("", p.Bottom(0), 170)
	c.Down("", o.Bottom(0), 170)
	c.Note(30, 186, 240, draw.Small, "If the index is lost, the relay builds it again from Postgres.")
	return c
}

// twins are the parts of the service on a laptop and in the cloud.
var twins = [][3]string{
	{"Edge", "the same Worker, in workerd", "Cloudflare Workers"},
	{"Program", "kind, a small Kubernetes", "k3s on one EC2 machine"},
	{"Database", "Postgres in a container", "RDS for PostgreSQL"},
	{"Search", "OpenSearch in a container", "OpenSearch Service"},
	{"Files", "SeaweedFS, which speaks S3", "S3"},
	{"Sign-in", "a stand-in, any address works", "Cognito with Google"},
	{"Permissions", "Cedar, in the app", "Cedar and Verified Permissions"},
}

// localAndCloud puts the laptop next to the cloud, part by part.
func localAndCloud() *canvas {
	c := draw.New(960, 490, "The same code on a laptop and in the cloud")
	c.Text(230, 52, draw.Heading, "On your laptop")
	c.Text(600, 52, draw.Heading, "In the cloud")
	for i, r := range twins {
		y := 72 + float64(i)*55
		c.Text(30, y+29, draw.Strong, r[0])
		c.Box(216, y, 340, 46, draw.Agent, r[1])
		c.Box(586, y, 344, 46, draw.Plain, r[2])
	}
	c.Text(30, 474, draw.Small, "make up starts the left side. It needs Docker and no cloud account.")
	return c
}

// upload follows a file from the browser to its facts.
func upload() *canvas {
	c := draw.New(960, 400, "An upload goes straight to S3, and a job in Postgres does the rest")
	b := c.Box(30, 130, 180, 110, draw.People, "The browser", "asks, sends, says it is done")
	api := c.Box(360, 30, 240, 84, draw.Plain, "The API", "checks type and size, signs a one-time address")
	s3 := c.Box(360, 256, 240, 84, draw.Store, "S3", "refuses any other file")
	jobs := c.Box(710, 30, 220, 84, draw.Store, "Jobs table", "waiting, then ready")
	w := c.Box(710, 256, 220, 84, draw.Agent, "A worker", "reads the file and extracts the facts")
	c.Arrow("1. May I send this?", pt{X: 100, Y: 130}, pt{X: 100, Y: 56}, pt{X: 360, Y: 56})
	c.Arrow("3. Done", pt{X: 170, Y: 130}, pt{X: 170, Y: 92}, pt{X: 360, Y: 92})
	c.Arrow("2. The file itself", b.Bottom(0), pt{X: 120, Y: 298}, s3.Left(0))
	c.Across("", api.Right(0), jobs.X)
	c.Down("4. next job", jobs.Bottom(0), w.Y)
	c.Across("", s3.Right(0), w.X)
	c.Text(30, 378, draw.Small, "The file never passes through our program, so a big one slows nobody down.")
	return c
}

// queues are three workspaces with files waiting.
var queues = []struct {
	name string
	jobs int
}{{"Acme, 1,000 files", 5}, {"Globex, 1 file", 1}, {"Initech, 2 files", 2}}

// fairQueue shows that one busy workspace cannot hold up the others.
func fairQueue() *canvas {
	c := draw.New(960, 340, "Each workspace gets its turn")
	c.Area(30, 30, 560, 226, "Files waiting, by workspace")
	for i, r := range queues {
		y := 66 + float64(i)*62
		c.Text(50, y+31, draw.Strong, r.name)
		for j := range r.jobs {
			c.Shape(250+float64(j)*62, y, 52, 50, turn(j), "job")
		}
	}
	w := c.Box(690, 101, 240, 84, draw.Agent, "A worker's next batch", "one job from each workspace")
	c.Across("", pt{X: 590, Y: 143}, w.X)
	c.Note(30, 292, 880, draw.Body, "A workspace also has a cap on how many of its jobs run at once. "+
		"If a worker dies, its job goes back in the queue when its time runs out.")
	return c
}

// boards are the dashboards and the question each answers.
var boards = [][2]string{
	{"App", "How well does each step work?"},
	{"LLM Gateway", "What do the models cost?"},
	{"Access", "Who gets in, who is refused?"},
	{"Platform", "How is each cloud service?"},
	{"Runtime", "Is a process slow or leaking?"},
	{"Delivery", "Do changes get to main?"},
}

// dashboards shows which dashboard answers which question.
func dashboards() *canvas {
	c := draw.New(960, 380, "Seven dashboards, from the overview to the details")
	o := c.Box(330, 24, 300, 84, draw.Agent, "Argus · Overview", "Is anything wrong now?")
	c.Down("which part?", o.Bottom(0), 158)
	c.Area(30, 158, 900, 200, "One dashboard for each question")
	for i, r := range boards {
		c.Box(50+float64(i%3)*290, 192+float64(i/3)*78, 280, 68, draw.Plain, r[0], r[1])
	}
	return c
}

// checks shows who asks whether the service is up, and how far each question goes.
func checks() *canvas {
	c := draw.New(960, 330, "Two checks every 5 minutes: Datadog asks the edge, the edge asks what is behind it")
	d := c.Box(30, 40, 200, 84, draw.Plain, "Datadog", "asks from two places in Europe")
	e := c.Box(370, 40, 200, 84, draw.Plain, "Edge Worker", "answers for itself")
	c.Area(700, 24, 230, 276, "Behind the tunnel")
	a := c.Box(716, 62, 198, 62, draw.Agent, "The app")
	c.Box(716, 214, 198, 62, draw.Store, "Postgres, OpenSearch")
	c.Down("and you?", a.Bottom(0), 214)
	c.Across("are you up?", d.Right(0), e.X)
	c.Across("and you?", pt{X: 570, Y: 93}, a.X)
	c.Arrow("what it heard", pt{X: 420, Y: 124}, pt{X: 420, Y: 200}, pt{X: 130, Y: 200}, d.Bottom(0))
	c.Note(30, 270, 440, draw.Small, "No answer for 15 minutes alerts. So does an edge that stops asking.")
	return c
}

// checksPhone is checks for a phone.
func checksPhone(p *phone) {
	p.Box(draw.Plain, "Datadog", "asks from two places in Europe")
	p.Down("are you up?")
	p.Box(draw.Plain, "Edge Worker", "answers for itself, and tells Datadog what it hears")
	p.Down("and you?")
	p.Area("Behind the tunnel", func() {
		p.Box(draw.Agent, "The app")
		p.Down("and you?")
		p.Box(draw.Store, "Postgres, OpenSearch")
	})
	p.Say(draw.Small, "No answer for 15 minutes alerts. So does an edge that stops asking.")
}

// overviewPhone is overview for a phone.
func overviewPhone(p *phone) {
	p.Box(draw.People, "People", "in the browser")
	p.Box(draw.Plain, "Programs and agents", "Connect, gRPC and MCP")
	p.Down("")
	p.Area("Cloudflare", func() {
		p.Box(draw.Plain, "Edge Worker", "serves the web UI, asks writes for a token or a sign-in, limits the rate")
	})
	p.Down("through a private tunnel")
	p.Area("One Go program, argus-platform, started in three roles", func() {
		p.Card(draw.Agent, "", programs...)
	})
	p.Down("")
	p.Area("Data in AWS", func() {
		p.Card(draw.Store, "", dataStores...)
	})
	p.Say(draw.Body, "Datadog sees all of it: traces, metrics, logs, model calls and browser sessions.")
}

// twoReposPhone is twoRepos for a phone.
func twoReposPhone(p *phone) {
	p.Area("argus-platform, the service", func() {
		for _, t := range platformParts {
			p.Box(draw.Plain, t)
		}
	})
	p.Down("builds on")
	p.Area("argus-knowledge-base, the product", func() {
		for _, t := range coreParts {
			p.Box(draw.Agent, t)
		}
	})
}

// oneRequestPhone is oneRequest for a phone.
func oneRequestPhone(p *phone) {
	for i, s := range requestChecks {
		if i > 0 {
			p.Down("yes")
		}
		tone := draw.Plain
		if i == len(requestChecks)-1 {
			tone = draw.Store
		}
		p.Box(tone, s.name, s.text, "If not: "+s.no)
	}
	p.Say(draw.Small, "The last check works even if the code above it has a mistake.")
}

// writeToSearchPhone is writeToSearch for a phone.
func writeToSearchPhone(p *phone) {
	p.Box(draw.Agent, "A write", "from an agent or a person")
	p.Down("")
	p.Box(draw.Store, "Postgres", "the row and its version, in one transaction", "Exact: read it here")
	p.Down("the relay")
	p.Box(draw.Store, "OpenSearch", "a copy, made for searching", "A second behind")
	p.Say(draw.Small, "If the index is lost, the relay builds it again from Postgres.")
}

// localAndCloudPhone is localAndCloud for a phone.
func localAndCloudPhone(p *phone) {
	for _, r := range twins {
		p.Card(draw.Plain, r[0], [2]string{"On your laptop", r[1]}, [2]string{"In the cloud", r[2]})
	}
	p.Say(draw.Small, "make up starts the laptop side. It needs Docker and no cloud account.")
}

// uploadPhone is upload for a phone.
func uploadPhone(p *phone) {
	p.Box(draw.People, "The browser", "asks, sends, says it is done")
	p.Down("1. May I send this?")
	p.Box(draw.Plain, "The API", "checks type and size, signs a one-time address")
	p.Skip()
	p.Box(draw.People, "The browser")
	p.Down("2. The file itself")
	p.Box(draw.Store, "S3", "refuses any other file")
	p.Skip()
	p.Box(draw.People, "The browser")
	p.Down("3. Done")
	p.Box(draw.Store, "Jobs table", "waiting, then ready")
	p.Down("4. next job")
	p.Box(draw.Agent, "A worker", "reads the file and extracts the facts")
	p.Say(draw.Small, "The file never passes through our program, so a big one slows nobody down.")
}

// turn is blue for the first job of a workspace, which is next, and dashed for those that wait.
func turn(place int) draw.Tone {
	if place == 0 {
		return draw.Agent
	}
	return draw.Quiet
}

// fairQueuePhone is fairQueue for a phone.
func fairQueuePhone(p *phone) {
	p.Area("Files waiting, by workspace", func() {
		for _, q := range queues {
			p.Say(draw.Strong, q.name)
			r := p.Reserve(40)
			for j := range q.jobs {
				p.Shape(r.X+float64(j)*52, r.Y, 44, 40, turn(j), "job")
			}
		}
	})
	p.Down("the first of each")
	p.Box(draw.Agent, "A worker's next batch", "one job from each workspace")
	p.Say(draw.Body, "A workspace also has a cap on how many of its jobs run at once. "+
		"If a worker dies, its job goes back in the queue when its time runs out.")
}

// dashboardsPhone is dashboards for a phone.
func dashboardsPhone(p *phone) {
	p.Box(draw.Agent, "Argus · Overview", "Is anything wrong now?")
	p.Down("which part?")
	p.Area("One dashboard for each question", func() {
		for _, b := range boards {
			p.Box(draw.Plain, b[0], b[1])
		}
	})
}

// The drawing of how a new version of core reaches the running service.

// coreSteps are the steps from a change in core to the running service.
var coreSteps = []struct {
	name, text string
	tone       draw.Tone
}{
	{"1. Core", "a change is merged there", draw.Source},
	{"2. The pin", "one pull request here, all checks", draw.Plain},
	{"3. Deploy", "new processes wait, old ones answer", draw.Plain},
	{"4. migrate", "all tables in one transaction", draw.Agent},
	{"5. Take over", "the new processes open, the old ones go", draw.Store},
}

// coreEnds are the three ways migrate can end.
var coreEnds = []struct {
	name, text string
	tone       draw.Tone
}{
	{"It failed", "Nothing changed. The old processes go on.", draw.Quiet},
	{"It only added", "Nobody notices. To go back, move the pin back and deploy.", draw.Store},
	{"It changed more", "The old processes lose the database. To go back, restore it first.", draw.Source},
}

// newCore shows the way of a new core, and what each end of migrate means.
func newCore() *canvas {
	c := draw.New(960, 330, "From a change in core to the running service")
	for i, s := range coreSteps {
		x := 30 + float64(i)*184
		c.Box(x, 40, 164, 110, s.tone, s.name, s.text)
		if i > 0 {
			c.Across("", pt{X: x - 20, Y: 95}, x)
		}
	}
	c.Rule(pt{X: 664, Y: 150}, pt{X: 664, Y: 180})
	c.Rule(pt{X: 173, Y: 180}, pt{X: 787, Y: 180})
	for i, e := range coreEnds {
		x := 30 + float64(i)*307
		b := c.Box(x, 210, 286, 90, e.tone, e.name, e.text)
		c.Down("", pt{X: b.Top(0).X, Y: 180}, b.Y)
	}
	return c
}

// newCorePhone is newCore for a phone.
func newCorePhone(p *phone) {
	for i, s := range coreSteps {
		if i > 0 {
			p.Down("")
		}
		p.Box(s.tone, s.name, s.text)
	}
	p.Skip()
	p.Say(draw.Body, "How migrate can end:")
	for _, e := range coreEnds {
		p.Box(e.tone, e.name, e.text)
	}
}
