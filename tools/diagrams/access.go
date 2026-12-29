// The diagrams about people: how somebody signs in, who a request is from, and how two engines decide about a right.
package main

import "github.com/gstamatakis95/argus-knowledge-base/tools/draw"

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
