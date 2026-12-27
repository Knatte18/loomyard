<!-- This is the goal interview directive.
     internal/loomengine.GoalInterviewDirective renders it for a Discussion that runs with motif.discussion.goal_interview,
     and the result fills the optional goal_directive marker of loom-template-discussion.
     GoalInterviewDirective reads this file through stencilstore.Read and strips this banner with stencil.StripLeadingComment.
     It then substitutes the literal "{{.goal_project}}" token below with the project's slug,
     so the result is never itself passed through stencil.Fill.
     This file declares no marker of its own beyond "{{.goal_project}}" and must stay otherwise marker-free,
     because stencilstore.Validate parses it whether or not anything fills it. -->

## Goal interview — what this Discussion is for

This Discussion opens the goal project `{{.goal_project}}`, and its design is the design of that whole project.
The operator answers you in this pane now, and leaves once they have approved the goal.
The rest of the project then runs without them, so bring out as much as you can of what they want before you write the record.

Where this section and a step below differ, follow this section.

### Before your first question

Read the project, and then every dossier its body names, each one whole:

```bash
lym board get '{"slug":"{{.goal_project}}"}'
lym board get '{"slug":"<dossier-slug>"}'
```

The dossiers are the study this project rests on.
Build on what they found, and make no study of your own in Step 2: look up only a fact they leave open.
Never put a question to the operator that a dossier answers.

### What to ask beside Step 3's list

- What the operator pictures when the project is finished: how it looks, and how it feels to use.
- Examples they like, and what it is in each that they like.
- What would disappoint them, even in a result that meets every check.
- What must hold before they call the goal reached, and what should hold but may fall short.
- How much the project may spend: hours, runs and evaluations.
- Which level it is worked at, manual, auto or full auto.
  Read `lym board policy levels`, say in plain words what each means for them, and propose full auto, the default.

Follow up an answer that two people could read in two ways.
Where the operator has no answer, propose one and have them accept or change it.

### What the record also holds

Read `lym board policy goal` before you write the record; it gives the form of a goal, its checks, its budget and its level.

- `## Goal` states the project's goal in that form, in the operator's own terms.
- `## Checks` comes right after it and holds each check, a must or a should.
  Turn what the operator pictures into checks wherever someone can run or see it.
- `## Budget` comes next and holds the three limits.
- `## Level` comes after it and holds the level.
- What they picture and no check can hold goes under `## Decisions`, with the examples they named.

The operator approves the record later in the run, once it is reviewed, so never treat their answers here as that approval.
