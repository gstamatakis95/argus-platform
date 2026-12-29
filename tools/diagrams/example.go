// The diagrams of examples/temper.

package main

import "github.com/gstamatakis95/argus-knowledge-base/tools/draw"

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
