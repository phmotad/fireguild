# 06: Curation

Bad memory is worse than none: the agent gets things wrong *with confidence*, because "it's in memory". Curation keeps memory correct, free of duplicates and current. It works at four levels, from cheapest to most expensive.

## 1. Write gate (every write, automatic)

| Check | Action |
|---|---|
| Exact duplicate (hash of the normalized text) | Creates no new item, adds the source to the existing one |
| Near-duplicate (embedding similarity above 0.92, same project and kind) | The new item becomes a `draft` with a `near_duplicate_of` edge to the existing one |
| Secrets and personal data | Masked. A text with more than half of it masked is rejected with a reason |
| Schema (kind, scope, evidence) | Without evidence the item is a `draft` and does not show up in default search |
| Size | Above 32 KiB per item, asks the agent to split it |

The 0.92 threshold is a starting point, to be calibrated with the reference set.

## 2. Lifecycle

```
draft ──approval──> active ──problem signal──> needs_review ──review──> active
                      │                                           └──> archived
                      └──── superseded ────> archived (superseded_by = new item)
```

- Default search returns only `active` items. `needs_review` items show up with a warning.
- Archiving can be undone. Physical deletion only happens for retention or a data removal request (08).

## 3. Curator agent (scheduled, weekly by default)

| Task | How it detects | Proposal |
|---|---|---|
| **Consolidate** | Grouping by embedding and by the same entity or file | A new item that replaces the group |
| **Contradictions** | Pairs on the same topic with opposite claims, detected by a model over the grouping's candidates | Marks both `needs_review` and links them with `contradicts`. **Does not pick a winner** |
| **Validity against the code** | The item cites a file that was removed, renamed or heavily changed by a merged PR since it was written | Item to `needs_review` |
| **Aging** | Not retrieved in 90 days and confidence below 0.5 | Archive |
| **Promote** | The same pattern in 3 or more sessions or PRs | Propose a rule. Promoting to a skill comes after 1.0 |
| **Negative feedback** | `memory_feedback` marking "wrong" or "outdated" | Item to `needs_review`, with the comment |

The curator **only proposes**. The risk policy below decides what is applied.

Implemented in `internal/curate`, `internal/memory/curation.go`, the panel under Memory → Curation and `fireguild curate`:

- **When:** once per ISO week, on `memory.curation_weekday` (Monday by default, `off` turns it off), after `memory.consolidation_hour` (3 a.m. if that is off), in memory's time zone. Owners and admins run it by hand in the panel or with `fireguild curate run`; `-force` runs the same week again.
- **What it reads:** only `active`, shared knowledge (visibility `org` or `team`). Private items never come in, and a group never mixes scopes (same project, visibility and team).
- **Validity against the code:** the git webhook keeps the files each merged PR removed, renamed (by the old name) or changed, with the line counts. An item that cites a file (`touches_file`) removed or renamed after its last write or check, or changed by 200 lines or more in total, goes to `needs_review` with the PR in the reason. Without a webhook on the project this check does not happen: the hub does not read HEAD.
- **Aging:** confidence below 0.5 and nothing in 90 days (search, context bundle, check or change). Facts, gotchas and module notes are archived right away (low risk), with "Undo" for 30 days. Decisions and rules become a high-risk proposal; if the curator dismisses it, they only come back after another 90 days.
- **Promote:** a `gotcha`, `decision` or `fact` with 3 or more distinct sessions, PRs or working notes behind it (its own source, the duplicates folded into it and the `derived_from` edges) produces a draft `rule` with the same text, linked by `derived_from`. High risk.
- **Consolidate and contradictions:** pairs by embedding (similarity 0.85 or more on the first chunk) and by a cited file in common become groups of up to 6 items, at most 30 groups per run. Each group goes in one call to the `contradictions` task (D13), which answers with merges (same kind only) and contradictions. A merge becomes a new draft item, linked by `derived_from`; approving it activates that item, which supersedes and archives the old ones. A contradiction puts both in `needs_review` and links them with `contradicts`, without picking a winner. Each pair's verdict is stored with the text's hash, and an unchanged group is not paid for again. Without a model this step is skipped and the rest runs.
- **Log:** each run keeps the items checked, proposals, changes applied, cost and notes. Each proposal (open or already applied) keeps its kind, risk, items, draft and reason. Approving, dismissing and undoing require curating every item in the proposal and go to the audit log. Whoever does not curate the items does not see the proposal.

## 4. Human review queue (panel)

Each proposal shows up as a **diff** (before and after), with the evidence and the affected items.

| Risk | Examples | Default approval |
|---|---|---|
| Low | Exact duplicate, archiving an item never used and of low confidence | Automatic, logged, and undoable for 30 days with one click |
| Medium | Merging items, fixing an outdated fact, `needs_review` → `active` | 1 project or team curator |
| High | Rules for the whole team or organization, archiving a decision | The scope's maintainer or an org admin |

A curator approves their own drafts too, as with skills (11): the item's history records who wrote it and who approved it.

Implemented in the panel under Memory → Curation (`internal/curate/view.go`):

- **Queue:** each person only sees the proposals whose items they curate (project or team maintainer, or org admin), with open, applied, dismissed, undone and all tabs, and filters by kind, risk and project.
- **Diff:** merges and rules show, line by line, the items' text before and the proposed draft after, with the kind on top (so a promotion shows `[gotcha]` becoming `[rule]`). Each proposal says what approving does and shows the evidence of the draft and of each item (justification, PR, files, confidence, use).
- **Batch:** open low and medium risk proposals have a checkbox to approve or dismiss many at once. High-risk ones are approved one by one; in a batch they are refused with the reason.
- **Age:** a proposal open for more than 14 days is highlighted as overdue, and the panel counts how many there are.
- **Undo:** automatic archiving has an Undo button for 30 days on the applied tab.

## Reference set (evaluation)

- **What it is:** real questions per organization, with the ids of the items that should come up, collected from sessions and `memory_feedback`.
- **When it runs:** on every change to search weights, embedding model or chunking, and after curation runs.
- **What it measures:** hit@5, MRR and the rate of answers with a `needs_review` or `archived` item on top.
- **Rule:** a change that makes the reference set worse does not go to production without an explicit decision.

Implemented in `internal/memory/eval.go`, `fireguild eval` and the panel under Memory → Evaluation:

- **Cases:** each has the question, the expected items and **who asked**. Search runs with that person's current access, so visibility is measured too. A case from someone who left the org is skipped and counted apart.
- **Where they come from:** a `useful` `memory_feedback` with a `query` becomes a case on its own (the question was real and the person said the item answered it). Others come in through `fireguild eval add` or `fireguild eval import` (YAML). An expected item that was superseded counts through its successor; one archived without a successor leaves the case.
- **Metrics:** hit@5, MRR (up to position 10) and the rate of cases with a `needs_review` item on top (default search does not return `archived`). Evaluation does not count as use: it leaves `retrieved_count` alone.
- **History:** each run is stored with the weights and the embedding model. `fireguild eval run` compares with the previous one, `-weights` tries other weights without changing the configuration and `-strict` fails if hit@5 or MRR got worse. The panel shows the run, the difference, the misses and a warning when it got worse.
- **Starting set:** `internal/memory/testdata/reference.yaml` has 23 items and 30 questions in Portuguese and English, worded differently from the items. With text only (no embeddings), search scores hit@5 0.97 and MRR 0.91; the test fails below 0.93 and 0.85.

## Curation panel metrics

For admins, at the top of the curation screen: duplicates stopped (exact folds plus near-duplicates, over everything written), active knowledge with evidence, items in `needs_review` with the average wait, open and overdue proposals, use by kind (active items and summed `useful_count`) and model cost per ISO week, split into consolidation (`extract`), curation (`contradictions`), summaries (`summarize`) and others. Each item's `useful_count` is on the item's page.
