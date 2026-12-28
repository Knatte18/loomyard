# Measured: the typed way of sending text to an agent

```yaml
date: 2026-12-28
commit: a62532aff
by: cuts-one-send-path, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-one-send-path | a62532aff, f88cf6117 | 40,455 → 40,429 | 55,540 → 55,537 | 53,338 → 53,332 | 773.3 → 774.2 | 56.3 → 58.2 | 103,916 → 103,891 | none over the limit | `version` 41.2 → 44.8 MB, not from the cut, see Spread | none | 4.1 to 5.9 | 26 fewer tests, with no behaviour of a real send uncovered. No other figure moved because of the cut. The other reason: the tests now prove the path that carries every message to an agent. Before the cut, 73 tests named the typed path or its fakes, and no real engine reaches that path. |

## Tests that are gone

35 names are gone and nine are new.

They tested only removed code:

- `TestScanPaneForNeedle` with its cases `absent`, `needle_straddling_a_wrap_boundary`,
  `single_occurrence_at_the_last_content_line`, `trailing_blank_lines_are_not_content`
  and `two_occurrences,_position_taken_from_the_last`: the pane is no longer searched for the sent text.
- `TestRun_Send_DeliveryVerification/baseline_occurrence_evicted_as_the_delivered_one_arrives_does_not_replay`,
  `/baseline_occurrences_scrolled_away_do_not_duplicate_the_delivery`,
  `/pre-existing_text_with_a_rising_count_verifies_delivery`,
  `/pre-existing_text_with_a_swallowed_send_reports_failure`,
  `/swallowed_first_attempt_succeeds_on_the_replay`
  and `/viewport_scrolling_without_delivery_still_reports_failure`: a paste is not counted in the pane and never repeated.
- `TestRun_Send_ConfirmsSubmission/a_text_that_has_not_appeared_when_the_window_closes_names_the_window_and_the_one_typing`,
  `/an_empty_box_after_a_never-appeared_text_means_the_submission_landed_late`
  and `/an_Enter_at_the_window's_close_is_followed_by_one_read_and_no_further_Enter`:
  these were rules of the typed path's own wait for the text and its own Enter loop.
- `TestSend_RefusesACoveredTarget/a_pause_added_after_a_swallowed_first_typing_refuses_the_replay`: there is no replay.
- `TestRunner_SessionMethods_ErrorOnPlainEngine`: an engine without the session methods no longer compiles.
- `TestGuardedPickerClose/a_failed_picker_capture_on_a_send_without_polls_fails_closed/runner-send`:
  every engine now reads whether its pane is idle, so no send goes without polls.
- `TestEngine_Overrides/Sequences`: it tested a setting of the fake engine that is gone.

Another test covers them:

- `TestComposeSend` with its cases `configured_settle`, `default_settle` and `zero_redraw_settle_reads_at_once`:
  the settle checks are `TestSubmitSettle`, with the same cases.
- `TestRun_Send_DeliveryVerification/plays_Escape_then_the_text_with_submit`: it is now
  `/one_paste_carries_the_text_and_its_Enter,_and_the_box_is_read_after_it`.
- `TestRun_Send_DeliveryVerification/never_delivered_reports_an_honest_failure`:
  `/a_failed_paste_is_the_send's_error_and_is_not_repeated`, and
  `TestRun_Send_ConfirmsSubmission/paste:_a_box_that_stays_unreadable_through_the_window_fails_without_a_key`.
- In `TestRun_Send_ConfirmsSubmission`:

  | Gone | Covered by |
  |---|---|
  | `Enters_under_a_clock_that_never_advances_stop_at_the_Enter_count` | `Enters_under_a_clock_that_never_advances_stop_at_the_read_count` |
  | `a_send_whose_window_closed_before_typing_began_says_nothing_was_typed` | `a_send_whose_window_closed_before_the_paste_says_nothing_was_pasted` |
  | `an_engine_without_the_idle_reading_gets_no_clear` | `an_engine_with_no_input-box_clear_gets_no_clear` |
  | `a_foreign_draft_gets_no_clear_key` and `box_holds_a_draft_of_other_text` | `paste:_a_foreign_draft_fails_without_a_key_and_quotes_the_draft` |
  | `box_holds_a_longer_draft_containing_the_short_sent_text` and `a_longer_draft_containing_a_long_sent_text's_start_is_not_held` | `paste:_the_sent_text_beside_a_draft_fails_without_a_key` |
  | `box_holds_a_collapsed_paste_placeholder` | `paste:_a_long_text's_placeholder_box_gets_the_guarded_Enter` |
  | `no_readable_box` | `paste:_a_box_that_stays_unreadable_through_the_window_fails_without_a_key` |
  | `box_holds_a_long_text's_wrapped_draft_once_then_clears` | `box_holds_the_text_once_then_clears`: the whole text is compared, whatever its length |

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798436010702095987-569093 | before | a62532aff | 773.3 | 56.3 | 55,540 | 53,338 | 40,455 | green |
| 1798437527806895446-833130 | after | e19546d5c | 778.5 | 76.1 | not read | not read | 39,237 | red |
| 1798437679643943456-853211 | after | 3dad17712 | 772.8 | 72.5 | 55,546 | 53,335 | 40,408 | red |
| 1798437831945803038-881120 | after | f88cf6117 | 774.2 | 58.2 | 55,537 | 53,332 | 40,429 | green |

- The two red runs give no figure of the cut: a red run ends before every test has run.
  The first failed in a test whose fake engine reported no turn end.
  The second passed every test, but two rows slept twelve seconds each on the wall clock, past what the package may sleep.
  Both were repaired in the tests alone, so the production code is the same in all three.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.029 (0.024–0.055) | 0.031 (0.024–0.038) | 41.2 (39.3–43.0) | 44.8 (43.5–45.6) |
| `--help` | 0.028 (0.023–0.037) | 0.027 (0.022–0.037) | 40.8 (39.9–42.0) | 43.8 (43.2–44.9) |
| `board list` | 0.598 (0.556–0.683) | 0.600 (0.545–0.694) | 48.9 (47.9–49.5) | 51.7 (51.1–52.4) |
| `config gate --resolved` | 0.046 (0.036–0.061) | 0.043 (0.037–0.056) | 43.3 (42.5–44.8) | 46.2 (45.2–47.4) |
| `quarry toc internal/gatecli` | 0.833 (0.741–0.886) | 0.834 (0.742–0.883) | 77.5 (74.7–82.1) | 81.4 (76.5–85.3) |
| `loom peers` | 0.747 (0.675–0.863) | 0.725 (0.666–0.887) | 102.9 (101.3–104.1) | 105.7 (104.3–106.3) |
| `loom lint-limits` | 1.153 (1.040–1.515) | 1.205 (1.076–1.483) | 268.5 (213.6–319.3) | 288.8 (235.1–321.8) |
| `fabric status` | 0.475 (0.393–0.618) | 0.501 (0.446–0.652) | 177.9 (141.4–178.9) | 180.7 (179.7–181.7) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3 MB in most commands, `version` included, which sends nothing to an agent.
  In six of them that is past the limit of 5 %.
  The rise does not come from the cut's code.
  15 more runs of `version` with each build, outside the measuring sandbox, gave 44.1 → 44.4 MB,
  and with a fresh copy of each binary 44.5 → 44.3 MB.
  A likely cause, not proven, is how the older file lay in the page cache during the first pass.
