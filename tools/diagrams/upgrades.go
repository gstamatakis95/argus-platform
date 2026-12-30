// The drawing of how a new version of core reaches the running service.

package main

import "github.com/gstamatakis95/argus-knowledge-base/tools/draw"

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
