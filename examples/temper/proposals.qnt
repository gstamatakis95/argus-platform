// Follow-up tasks that an agent proposes from what argus knows, as an app on Temper. argus says what is true. This app
// says what may be done about it: a person approves before a task starts, and never the person whose agent asked.
//
// The part between the temper:generated lines is written by Temper's own generator from the rest of the file.
module proposal_record {
  import temper.* from "./temper"

  type ProposalId = Id
  type Phase = Proposed | Approved | Acting | Unsure | Done | Failed | Outdated | Rejected | Expired
  type Row = { phase: Phase, customer: str, task: str, reason: str, fact: str, statement: str, quote: str, source: str, asked_for: User,
    decided_by: Opt[User], person_said_yes: bool, yeses: int, starts: int }
  type Msg = NoMsgs
  type Ask = NoAsks
  type ProposeIn = { customer: str, task: str, reason: str, fact: str, statement: str, quote: str, source: str }

  pure val record: RecordDecl = { name: "Proposal", status: "phase" }
  pure val moves: List[MoveDecl[Phase]] = [
    { name: "propose", from: FirstMove },
    { name: "approve", from: Statuses([Proposed, Unsure, Failed]) },
    { name: "reject", from: Statuses([Proposed, Unsure, Failed]) },
    { name: "expire", from: Statuses([Proposed]) },
    { name: "start", from: Statuses([Approved]) },
    { name: "outdate", from: Statuses([Approved]) },
    { name: "finish", from: Statuses([Acting]) },
    { name: "fail", from: Statuses([Acting]) },
    { name: "lose", from: Statuses([Acting]) },
  ]
  pure val status_timers: List[StatusTimer[Phase]] = [
    { name: "nobody_answered", while_in: Proposed, after: whole_days(7), fires: "expire" },
    { name: "agent_went_silent", while_in: Acting, after: minutes(5), fires: "lose" },
  ]

  pure def propose_guard(i: ProposeIn, c: Ctx): bool = and {
    require(i.fact != "", "A proposal names the fact it rests on."),
    require(i.quote != "", "A proposal quotes where the fact was said."),
  }
  pure def propose_apply(i: ProposeIn, c: Ctx): Move[Row, Do, Msg, Ask] = {
    next: { phase: Proposed, customer: i.customer, task: i.task, reason: i.reason, fact: i.fact,
      statement: i.statement, quote: i.quote,
      source: i.source, asked_for: acting_for(c), decided_by: None, person_said_yes: false, yeses: 0, starts: 0 }, follow: [] }

  pure def their_own(t: Row, c: Ctx): bool = acting_for(c) == t.asked_for
  pure def approve_guard(t: Row, i: NoInput, c: Ctx): bool = require(is_person(c), "Only a person approves.")
  pure def approve_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = {
    next: { ...t, phase: Approved, decided_by: Some(acting_for(c)), person_said_yes: is_person(c),
      yeses: t.starts + 1 }, follow: [] }
  pure def reject_guard(t: Row, i: NoInput, c: Ctx): bool = require(is_person(c), "Only a person rejects.")
  pure def reject_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = {
    next: { ...t, phase: Rejected, decided_by: Some(acting_for(c)) }, follow: [] }
  pure def expire_guard(t: Row, i: NoInput, c: Ctx): bool = require(by_timer(c), "Only the clock lets a proposal expire.")
  pure def expire_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = { next: { ...t, phase: Expired }, follow: [] }

  pure def start_guard(t: Row, i: NoInput, c: Ctx): bool = true
  pure def start_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = {
    next: { ...t, phase: Acting, starts: t.starts + 1 }, follow: [] }
  pure def outdate_guard(t: Row, i: NoInput, c: Ctx): bool = true
  pure def outdate_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = { next: { ...t, phase: Outdated }, follow: [] }
  pure def finish_guard(t: Row, i: NoInput, c: Ctx): bool = true
  pure def finish_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = { next: { ...t, phase: Done }, follow: [] }
  pure def fail_guard(t: Row, i: NoInput, c: Ctx): bool = true
  pure def fail_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = { next: { ...t, phase: Failed }, follow: [] }
  pure def lose_guard(t: Row, i: NoInput, c: Ctx): bool = require(by_timer(c), "Only the clock gives up on a task.")
  pure def lose_apply(t: Row, i: NoInput, c: Ctx): Move[Row, Do, Msg, Ask] = { next: { ...t, phase: Unsure }, follow: [] }
  // temper:generated begin
  type Do =
    | DoPropose(ProposeIn)
    | DoApprove(NoInput)
    | DoReject(NoInput)
    | DoExpire(NoInput)
    | DoStart(NoInput)
    | DoOutdate(NoInput)
    | DoFinish(NoInput)
    | DoFail(NoInput)
    | DoLose(NoInput)
  var proposal_record_rows: ProposalId -> Row
  var proposal_record_out: List[Follow[Do, Msg, Ask]]
  action proposal_record_init: bool = all {
    proposal_record_rows' = Map(),
    proposal_record_out' = [],
  }
  action proposal_record_keep: bool = all {
    proposal_record_rows' = proposal_record_rows,
    proposal_record_out' = [],
  }
  action do_propose(id: ProposalId, i: ProposeIn, c: Ctx): bool = {
    all {
      not(proposal_record_rows.keys().contains(id)),
      propose_guard(i, c),
      proposal_record_rows' = proposal_record_rows.put(id, propose_apply(i, c).next),
      proposal_record_out' = propose_apply(i, c).follow.concat(if (propose_apply(i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (propose_apply(i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []),
    }
  }
  action do_approve(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Proposed, Unsure, Failed).contains(proposal_record_rows.get(id).phase),
      approve_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, approve_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = approve_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and approve_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(approve_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and approve_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(approve_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action do_reject(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Proposed, Unsure, Failed).contains(proposal_record_rows.get(id).phase),
      reject_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, reject_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = reject_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and reject_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(reject_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and reject_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(reject_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action do_expire(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Proposed).contains(proposal_record_rows.get(id).phase),
      expire_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, expire_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = expire_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and expire_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(expire_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and expire_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(expire_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action do_start(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Approved).contains(proposal_record_rows.get(id).phase),
      start_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, start_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = start_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and start_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(start_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and start_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(start_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action do_outdate(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Approved).contains(proposal_record_rows.get(id).phase),
      outdate_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, outdate_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = outdate_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and outdate_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(outdate_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and outdate_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(outdate_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action do_finish(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Acting).contains(proposal_record_rows.get(id).phase),
      finish_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, finish_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = finish_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and finish_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(finish_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and finish_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(finish_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action do_fail(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Acting).contains(proposal_record_rows.get(id).phase),
      fail_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, fail_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = fail_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and fail_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(fail_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and fail_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(fail_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action do_lose(id: ProposalId, i: NoInput, c: Ctx): bool = {
    all {
      proposal_record_rows.keys().contains(id),
      Set(Acting).contains(proposal_record_rows.get(id).phase),
      lose_guard(proposal_record_rows.get(id), i, c),
      proposal_record_rows' = proposal_record_rows.put(id, lose_apply(proposal_record_rows.get(id), i, c).next),
      proposal_record_out' = lose_apply(proposal_record_rows.get(id), i, c).follow.concat(if (not(proposal_record_rows.get(id).phase == Proposed) and lose_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed) [ArmTimer({ timer: "nobody_answered", input: DoExpire(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Proposed and not(lose_apply(proposal_record_rows.get(id), i, c).next.phase == Proposed)) [CancelTimer("nobody_answered")] else []).concat(if (not(proposal_record_rows.get(id).phase == Acting) and lose_apply(proposal_record_rows.get(id), i, c).next.phase == Acting) [ArmTimer({ timer: "agent_went_silent", input: DoLose(Nothing) })] else []).concat(if (proposal_record_rows.get(id).phase == Acting and not(lose_apply(proposal_record_rows.get(id), i, c).next.phase == Acting)) [CancelTimer("agent_went_silent")] else []),
    }
  }
  action proposal_record_step(c: Ctx): bool = {
    nondet id = oneOf(wrapper_ids)
    any {
      { nondet k_customer = oneOf(Set("a", "b")) nondet k_task = oneOf(Set("a", "b")) nondet k_reason = oneOf(Set("a", "b")) nondet k_fact = oneOf(Set("a", "b")) nondet k_statement = oneOf(Set("a", "b")) nondet k_quote = oneOf(Set("a", "b")) nondet k_source = oneOf(Set("a", "b")) do_propose(id, { customer: k_customer, task: k_task, reason: k_reason, fact: k_fact, statement: k_statement, quote: k_quote, source: k_source, }, c) },
      { do_approve(id, Nothing, c) },
      { do_reject(id, Nothing, c) },
      { do_expire(id, Nothing, c) },
      { do_start(id, Nothing, c) },
      { do_outdate(id, Nothing, c) },
      { do_finish(id, Nothing, c) },
      { do_fail(id, Nothing, c) },
      { do_lose(id, Nothing, c) },
    }
  }
  // temper:generated end

  val every_start_has_its_own_yes: bool = rule(
    every(proposal_record_rows, t => t.starts <= t.yeses and (t.phase == Approved implies t.starts < t.yeses)),
    "Each start of a task has its own yes from a person.")
  val the_yes_came_from_a_person: bool = rule(
    every(proposal_record_rows, t => (t.phase == Approved or t.starts > 0) implies t.person_said_yes),
    "The yes behind a task came from a person, never from an agent.")
  val every_proposal_names_its_fact: bool = rule(
    every(proposal_record_rows, t => t.fact != ""),
    "Every proposal names the fact it rests on.")
}

module proposals {
  import temper.* from "./temper"
  import proposal_record as proposal_record

  pure val roles: List[str] = ["owner", "reviewer"]
  pure val statements: List[Statement] = [
    { decide: Permit, who: HasRole("owner"), what: ChangesOfApp(AppPropose), when: Always },
    { decide: Permit, who: HasRole("owner"), what: ChangesOfApp(AppDeploy), when: Always },
    { decide: Permit, who: HasRole("owner"), what: ChangesOfApp(AppGiveGrant), when: Always },
    { decide: Permit, who: HasRole("owner"), what: ChangesOfApp(AppTakeGrant), when: Always },
    // A timer acts as whoever armed it, so the agent may make the two moves of the clock. Their guards keep it from
    // making them itself.
    { decide: Permit, who: CallerAgent, what: MovesOf({ record: "Proposal", moves: ["propose", "expire", "start", "outdate", "finish", "fail", "lose"] }), when: Always },
    { decide: Permit, who: HasRole("reviewer"), what: MovesOf({ record: "Proposal", moves: ["approve", "reject"] }), when: Always },
    { decide: Forbid, who: CallerAgent, what: MovesOf({ record: "Proposal", moves: ["approve", "reject"] }), when: Always },
    { decide: Forbid, who: CallerPerson, what: MovesOf({ record: "Proposal", moves: ["approve"] }), when: WhenHolds("their_own") },
    { decide: Permit, who: CallerPerson, what: ReadsOf({ record: "Proposal", fields: AllFields }), when: Always },
    { decide: Permit, who: CallerAgent, what: ReadsOf({ record: "Proposal", fields: AllFields }), when: Always },
  ]
  // temper:generated begin
  var now: Time
  action init: bool = all {
    now' = wrapper_start,
    proposal_record::proposal_record_init,
  }
  action step: bool = {
    nondet principal = oneOf(wrapper_people)
    val c: Ctx = { now: now, principal: principal, cause: ByRequest }
    all {
      now' = after(now, seconds(1)),
      any {
        all {
          proposal_record::proposal_record_step(c),
        },
      },
    }
  }
  // temper:generated end
}
