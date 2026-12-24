// The diagrams about how the service runs: what is where, and what happens to a request, a write and an upload.
package main

import "github.com/gstamatakis95/argus-core/tools/draw"

// programs are the parts of the service that run as programs.
var programs = [][2]string{
	{"serve", "answers every request"},
	{"worker", "reads files, runs the agents"},
	{"relay", "keeps search up to date"},
	{"argus-access", "who may do what"},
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
	c.Box(495, 30, 435, 60, draw.Plain, "Programs and agents", "REST, gRPC and MCP")
	c.Area(30, 124, 900, 104, "Cloudflare")
	c.Box(50, 156, 860, 60, draw.Plain, "Edge Worker",
		"serves the web UI, asks writes for the API token, limits the rate")
	c.Down("", pt{X: 247, Y: 90}, 124)
	c.Down("", pt{X: 712, Y: 90}, 124)
	c.Area(30, 268, 900, 150, "One Go program, argus-platform, and the access service next to it")
	for i, t := range programs {
		tone := draw.Agent
		if i == 3 {
			tone = draw.People
		}
		c.Box(50+float64(i)*218, 312, 206, 84, tone, t[0], t[1])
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

// coreParts is what argus-core holds.
var coreParts = []string{"Algorithms and reasoning", "The workbench", "The API and the agent tools",
	"Interfaces, each with a simple default"}

// platformParts is what argus-platform holds.
var platformParts = []string{"Sign-in, workspaces, teams and roles", "OpenSearch, S3 and Datadog adapters",
	"Edge Worker and local stack", "Terraform for everything in the cloud"}

// twoRepos shows what belongs to core and what belongs here.
func twoRepos() *canvas {
	c := draw.New(960, 330, "What is in argus-core and what is in argus-platform")
	c.Area(30, 30, 400, 270, "argus-core, the product")
	for i, t := range coreParts {
		c.Box(50, 72+float64(i)*54, 360, 44, draw.Agent, t)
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
	{"Edge", "Does a write carry the API token? Is this caller too fast?", "401 or 429"},
	{"Who is it?", "The workspace comes from the token, not from the request.", "401"},
	{"May they?", "The access service checks this action here.", "403"},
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
	{"Permissions", "cedar-go", "Verified Permissions"},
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
	s := c.Box(716, 214, 198, 62, draw.People, "Access service")
	c.Box(716, 150, 198, 40, draw.Store, "Postgres, OpenSearch")
	c.Down("", a.Bottom(0), 150)
	c.Across("are you up?", d.Right(0), e.X)
	c.Across("and you?", pt{X: 570, Y: 93}, a.X)
	c.Arrow("", pt{X: 520, Y: 124}, pt{X: 520, Y: 245}, s.Left(0))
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
		p.Box(draw.Agent, "The app", "with Postgres and OpenSearch")
		p.Box(draw.People, "Access service")
	})
	p.Say(draw.Small, "No answer for 15 minutes alerts. So does an edge that stops asking.")
}

// overviewPhone is overview for a phone.
func overviewPhone(p *phone) {
	p.Box(draw.People, "People", "in the browser")
	p.Box(draw.Plain, "Programs and agents", "REST, gRPC and MCP")
	p.Down("")
	p.Area("Cloudflare", func() {
		p.Box(draw.Plain, "Edge Worker", "serves the web UI, asks writes for the API token, limits the rate")
	})
	p.Down("through a private tunnel")
	p.Area("One Go program, argus-platform, and the access service next to it", func() {
		p.Card(draw.Agent, "", programs[:3]...)
		p.Card(draw.People, "", programs[3])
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
	p.Area("argus-core, the product", func() {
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
