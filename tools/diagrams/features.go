// The diagram of what the service adds to Argus.
package main

import "github.com/gstamatakis95/argus-knowledge-base/tools/draw"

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
