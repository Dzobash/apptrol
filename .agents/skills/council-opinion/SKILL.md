---
name: council-opinion
description: Ask models from every available maker the same question, remove weak answers, let them discuss hard questions in more rounds, and give one recommendation. Use when the owner says "council opinion" or "small council", or wants several opinions or "all models" on a question, idea, plan, or decision. Changes nothing. To review and fix a change, use council.
---

# Council Opinion

Many different views, one clear answer, and no edits. Most questions need one round. Hard ones can take up to five.

The owner's request approves these launches. Run this only as the coordinator. Any other agent reports back instead.

## 1. Set the question

Write the question in one or two sentences, with the facts and limits a reader needs. Ask the owner first only if a different reading would change the answer. Leave out your own view and any favourite of the owner, because both steer the answers.

## 2. Pick the seats

Use one seat per maker, as [routing: Councils](../../../.agents/routing.md#councils) lists them. Each seat is a job: `JOB: opinion; risk=<risk>; seat=<route name>`.

- **Default:** every seat that the quota tool does not refuse.
- **"small council":** only the `opus`, `sol`, and `neon` seats.
- **"high":** `opus`, `sol`, and `neon` use `high` effort. The quota tool accepts this for these three seats, also where the table lists `medium`.
- **"deep":** the seats discuss the question in more rounds, as section 5 describes.

Continue with at least three makers. With fewer, tell the owner and ask. Say in one line which seats are missing and why.

## 3. Ask

Launch all seats together with `delegate_task`: `role: "research"`, `isolation: "shared"`, fresh sessions. A seat without a free slot follows as soon as it can. Then end your turn. Use the brief template in `routing.md` with the seat's JOB line and the role `helper`, and give every seat the same task:

```text
Answer on your own. Read-only: do not edit files, start agents, or contact anyone.
Question: <question>
Facts and limits: <facts>
Files to read: <paths, or none>
Reply in at most 40 lines:
1. Your answer in one sentence.
2. The strongest reasons, each with evidence: file:line, a source link, or "judgment".
3. The best argument against your answer.
4. What others may overlook.
5. How sure you are (low, medium, high), and what would change your mind.
6. Only if the question names options: a score from 1 to 10 for each, with the reason in a few words.
```

Never show one seat another seat's answer in this round. If a seat fails, retry as `routing.md` allows, or go on without it.

## 4. Remove weak answers

Wait for all seats. Then check each claim that matters for the decision against the files or the source.

**Drop** a point that is wrong, has no support although the decision depends on it, ignores a stated limit, or answers a different question. Drop a whole answer only if nothing useful is left.

**Never drop** a point because the model is small, because it stands alone, or because you disagree. One seat can be right against all others. Five seats that repeat the same unchecked claim are not evidence. If you cannot check an important point, keep it and mark it as unchecked.

## 5. More rounds for hard questions

Go on after round 1 if the owner said "deep" or named more than one round, or if good answers contradict each other on the point that decides the question and checking facts does not settle it. Otherwise go to section 6.

1. Continue the seats that still have a useful answer with `t3_thread_send`. The message begins with `FOLLOW-UP: council opinion, round <n>`. Go on without a seat that is refused.
2. Send all of them the same list: the strongest points for each side that survived section 4. Leave out names, votes, and your own view.
3. Ask: "Which point is wrong or weaker than it looks, and why? What is missing? Give your answer now, and say what changed your mind, if anything did. Agreeing only to agree does not help."
4. Repeat section 4 for the new points.

**Stop** after a round that brings no new point that matters, or when the limit is reached: five rounds in total, unless the owner named another number. Agreement is not the goal: a clear remaining disagreement is a useful result.

## 6. Answer

Lead with the recommendation. It is your judgment of the evidence, not a vote count. Keep it short and in plain language:

- **Recommendation:** what to do and the main reason
- **They agree on:** the points that survived your check
- **They differ on:** each side and what decides it
- **Only one model saw:** useful ideas, with the model's name
- **Dropped:** one line per point or answer, with the model and the reason
- **Scores:** only for named options, the lowest and highest score of each and why they differ. Never an average
- **Not sure:** open facts and how to settle them
- **Seats:** who answered, who was missing, and how many rounds it took

Stop there. An opinion approves nothing: it is not a review under `AGENTS.md` Section 7, and acting on it needs the normal plan and OK.
