<!-- This is the darn writer prompt's passage on handing the task back, for a run whose darn.switch_profile_to names a run profile.
     darnengine.DarnTable fills profile_switch_marker_path and switch_profile_to, and puts it after the Step 4 list and any report passage.
     An empty darn.switch_profile_to leaves it out. -->

## When the task needs a search or a design choice

This task runs on a cheap profile, because its text names each place to change and says what the code shall do there.
Hand the task back as soon as that proves wrong, before or after you have changed code:

- You have to search for more places to change than the task names.
- You have to choose between designs, because the task leaves open what the code shall do.

Reading the named code, its callers and its tests is no search, but finding that one of them must change in a way the task does not say is one.
How you word a test or name a variable is no design choice.
Ask nobody first, and never guess to avoid handing back: a wrong change costs more than a new start.

To hand the task back, do these steps and nothing after them:

1. Undo every change you have not committed, and leave your commits as they are.
2. Write one to three sentences to the file `{{.profile_switch_marker_path}}`:
   the places you would have to search for, or the designs you would have to choose between.
3. Write the same sentences as the change description, and end your turn.

lym then keeps your commits under a tag, moves the task branch back to the run's start commit,
and goes on under the profile `{{.switch_profile_to}}` with a new writer that reads your sentences.
