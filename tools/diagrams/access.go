// The diagrams about people: invites, what a role lets someone do, and whose name a request carries.
package main

import "github.com/gstamatakis95/argus-core/tools/draw"

// invite follows an invite through the product. Nothing is sent by e-mail.
func invite() *canvas {
	c := draw.New(960, 340, "An invite waits in the product until the person signs in")
	a := c.Box(30, 100, 230, 100, draw.People, "An admin invites", "a Google address, a role, and teams if they like")
	b := c.Box(330, 100, 230, 100, draw.Store, "The invite waits", "for up to 30 days, no mail is sent")
	d := c.Box(630, 100, 300, 100, draw.People, "The person signs in",
		"with that Google address, and finds it under Invites")
	c.Across("", a.Right(0), b.X)
	c.Across("", b.Right(0), d.X)
	c.Box(30, 266, 230, 44, draw.Quiet, "Taken back by the admin")
	c.Box(330, 266, 230, 44, draw.Quiet, "Expired")
	c.Box(630, 266, 140, 44, draw.Store, "Accepted")
	c.Box(790, 266, 140, 44, draw.Quiet, "Rejected")
	c.Dashed("", b.Bottom(-80), pt{X: 365, Y: 234}, pt{X: 145, Y: 234}, pt{X: 145, Y: 266})
	c.Dashed("", b.Bottom(0), pt{X: 445, Y: 266})
	c.Down("", pt{X: 700, Y: 200}, 266)
	c.Down("", pt{X: 860, Y: 200}, 266)
	c.Text(30, 56, draw.Heading, "Everything happens inside Argus")
	return c
}

// roles are the roles, each with what it adds to the one before.
var roles = [][2]string{
	{"Viewer", "reads, asks"},
	{"Reviewer", "accepts, rejects"},
	{"Editor", "edits, uploads"},
	{"Admin", "manages people"},
	{"Owner", "everything"},
}

// permissions shows how roles, teams and namespaces add up for one person.
func permissions() *canvas {
	c := draw.New(960, 400, "One person's rights: their own role plus the roles of their teams")
	c.Box(30, 40, 200, 70, draw.People, "Dana", "a member")
	c.Box(30, 180, 200, 70, draw.People, "Support team", "Dana is in it")
	c.Box(330, 40, 260, 70, draw.Plain, "Viewer", "on the whole workspace")
	c.Box(330, 180, 260, 70, draw.Plain, "Editor", "on the namespace “calls” only")
	c.Across("", pt{X: 230, Y: 75}, 330)
	c.Across("", pt{X: 230, Y: 215}, 330)
	c.Down("", pt{X: 130, Y: 110}, 180)
	c.Box(690, 40, 240, 70, draw.Store, "Read everything", "every namespace")
	c.Box(690, 180, 240, 70, draw.Store, "Edit and upload", "in “calls”")
	c.Across("", pt{X: 590, Y: 75}, 690)
	c.Across("", pt{X: 590, Y: 215}, 690)
	for i, t := range roles {
		x := 30 + float64(i)*184
		c.Box(x, 310, 164, 60, draw.Plain, t[0], t[1])
		if i > 0 {
			c.Across("", pt{X: x - 20, Y: 340}, x)
		}
	}
	c.Text(30, 296, draw.Small, "Each role can do all that the one before it can:")
	return c
}

// callers are the kinds of request, by what they prove.
var callers = []struct {
	proof, detail, who, name, reach, how string
	tone                                 draw.Tone
}{
	{"A person's token", "from their sign-in", "That person", "their verified address", "Their own",
		"any other name is replaced", draw.People},
	{"An API token", "of the app or of the edge", "A machine", "it says whom it acts for", "Those of whom it names",
		"as a script needs", draw.Agent},
	{"Neither, by default", "a browser through the edge", "Like a machine", "it says whom it acts for",
		"Those of whom it names", "open until people sign in", draw.Quiet},
	{"Neither, sign-in required", "a browser through the edge", "A visitor", "without a name", "Nobody's",
		"the answer is 403", draw.Quiet},
}

// whoAsks shows what a request proves, the name it gets for that and the alerts it reaches.
func whoAsks() *canvas {
	c := draw.New(960, 440, "What a request proves, and whose alerts it reaches")
	c.Text(30, 34, draw.Heading, "It carries")
	c.Text(360, 34, draw.Heading, "So it is made for")
	c.Text(690, 34, draw.Heading, "Alerts it reaches")
	for i, r := range callers {
		y := 54 + float64(i)*92
		a := c.Box(30, y, 240, 74, r.tone, r.proof, r.detail)
		b := c.Box(360, y, 240, 74, r.tone, r.who, r.name)
		d := c.Box(690, y, 240, 74, draw.Store, r.reach, r.how)
		c.Across("", a.Right(0), b.X)
		c.Across("", b.Right(0), d.X)
	}
	return c
}

// invitePhone is invite for a phone.
func invitePhone(p *phone) {
	p.Say(draw.Heading, "Everything happens inside Argus")
	p.Box(draw.People, "An admin invites", "a Google address, a role, and teams if they like")
	p.Down("")
	p.Box(draw.Store, "The invite waits", "for up to 30 days, no mail is sent")
	p.Branch(func() {
		p.Box(draw.Quiet, "Taken back by the admin")
		p.Box(draw.Quiet, "Expired")
		p.Box(draw.People, "The person signs in", "with that Google address, and finds it under Invites")
	})
	p.Down("")
	p.Pair(draw.Plain, []string{"Accepted"}, []string{"Rejected"})
}

// permissionsPhone is permissions for a phone.
func permissionsPhone(p *phone) {
	p.Area("Dana, a member", func() {
		p.Box(draw.Plain, "Viewer", "on the whole workspace")
		p.Down("")
		p.Box(draw.Store, "Read everything", "every namespace")
	})
	p.Area("Support team, Dana is in it", func() {
		p.Box(draw.Plain, "Editor", "on the namespace “calls” only")
		p.Down("")
		p.Box(draw.Store, "Edit and upload", "in “calls”")
	})
	p.Skip()
	p.Say(draw.Small, "Each role can do all that the one before it can:")
	p.Card(draw.Plain, "", roles...)
}

// whoAsksPhone is whoAsks for a phone.
func whoAsksPhone(p *phone) {
	p.Say(draw.Small, "What a request carries, so for whom it is made, and whose alerts it reaches")
	for _, r := range callers {
		p.Card(r.tone, r.proof, [2]string{"It is", r.detail}, [2]string{"Made for", r.who + ", " + r.name},
			[2]string{"Reaches", r.reach + ", " + r.how})
	}
}

// agentRights shows where the work of an agent is checked and done.
func agentRights() *canvas {
	c := draw.New(960, 310, "An agent has the rights of the person it works for")
	agent := c.Box(30, 105, 190, 100, draw.Agent, "An agent", "with the token of the person it works for")
	graph := c.Box(300, 40, 270, 86, draw.Plain, "Work on the graph", "the gate checks each step, then core does it")
	people := c.Box(300, 184, 270, 86, draw.Plain, "Work on people and rights", "the access service does it")
	c.Box(660, 105, 270, 100, draw.People, "What may the person do?", "their roles and those of their teams decide")
	c.Arrow("", agent.Right(0), pt{X: 260, Y: 155}, pt{X: 260, Y: 83}, graph.Left(0))
	c.Arrow("", agent.Right(0), pt{X: 260, Y: 155}, pt{X: 260, Y: 227}, people.Left(0))
	c.Arrow("", graph.Right(0), pt{X: 615, Y: 83}, pt{X: 615, Y: 135}, pt{X: 660, Y: 135})
	c.Arrow("", people.Right(0), pt{X: 615, Y: 227}, pt{X: 615, Y: 175}, pt{X: 660, Y: 175})
	return c
}

// agentRightsPhone is agentRights for a phone.
func agentRightsPhone(p *phone) {
	p.Box(draw.Agent, "An agent", "with the token of the person it works for")
	p.Branch(func() {
		p.Box(draw.Plain, "Work on the graph", "the gate checks each step, then core does it")
		p.Box(draw.Plain, "Work on people and rights", "the access service does it")
	})
	p.Down("both ask")
	p.Box(draw.People, "What may the person do?", "their roles and those of their teams decide")
}
