// arm_test.go pins which windows are given a desktop before their launch, and which desktop that is.

package kwinplace

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFlow_ArmDesktop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		setup func(h *flowHarness)
		// wantPlugin is the plugin name ArmDesktop returns, "" for none.
		wantPlugin string
		wantArms   []armCall
		// wantErr is what the error holds, "" for none.
		wantErr string
	}{
		{
			name:       "TheWindowIsArmedOnItsPlannedDesktop",
			setup:      func(h *flowHarness) { h.parentOn("d2") },
			wantPlugin: "lym-kwinplace-armed",
			wantArms:   []armCall{{tilingOutput: "DP", desktop: "d2", title: "T1!", within: armScriptLockWait}},
		},
		{
			name: "AFullDesktopIsPassedToTheNextOne",
			setup: func(h *flowHarness) {
				h.parentOn("d2")
				h.windows = append(h.windows, planWindow(2, "d2"), planWindow(3, "d2"), planWindow(4, "d2"))
				h.tiles["d2"] = tilesHolding("w2", "w3", "w4")
			},
			wantPlugin: "lym-kwinplace-armed",
			wantArms:   []armCall{{tilingOutput: "DP", desktop: "d3", title: "T1!", within: armScriptLockWait}},
		},
		{
			name:  "ModeOffArmsNothing",
			setup: func(h *flowHarness) { h.req.Mode = "off" },
		},
		{
			name:  "ATargetOnTheCurrentDesktopArmsNothing",
			setup: func(h *flowHarness) { h.req.Prime, h.req.Parent = true, "" },
		},
		{
			name: "AParentThatSettlesWhileTheLaunchWaitsAnchorsWhereItsWindowNowIs",
			setup: func(h *flowHarness) {
				h.reopen(parentName, 9)
				h.onSleep = func(int) {
					h.parentOn("d3")
					h.windows = append(h.windows, planWindow(9, "d2"))
				}
			},
			wantPlugin: "lym-kwinplace-armed",
			wantArms:   []armCall{{tilingOutput: "DP", desktop: "d2", title: "T1!", within: armScriptLockWait}},
		},
		{
			name: "AParentThatNeverSettlesCountsFromAStandInReadAfterTheWait",
			setup: func(h *flowHarness) {
				h.reopen(parentName, 9)
				h.req.Mode = "next"
				h.onSleep = func(n int) {
					if n == 1 {
						// The title reopen recorded for the parent's window.
						parent := planWindow(9, "d3")
						parent.Caption = "T!"
						h.windows = append(h.windows, parent)
					}
				}
			},
			wantPlugin: "lym-kwinplace-armed",
			wantArms:   []armCall{{tilingOutput: "DP", desktop: "d3", title: "T1!", within: armScriptLockWait}},
		},
		{
			name: "AParentWithNoEntryIsFoundByItsTitle",
			setup: func(h *flowHarness) {
				h.req.ParentTitle = "T9!"
				h.windows = append(h.windows, planWindow(9, "d2"))
			},
			wantPlugin: "lym-kwinplace-armed",
			wantArms:   []armCall{{tilingOutput: "DP", desktop: "d2", title: "T1!", within: armScriptLockWait}},
		},
		{
			name: "AFailedArmIsReturned",
			setup: func(h *flowHarness) {
				h.parentOn("d2")
				h.armErr = errors.New("arm broke")
			},
			wantArms: []armCall{{tilingOutput: "DP", desktop: "d2", title: "T1!", within: armScriptLockWait}},
			wantErr:  "arm broke",
		},
		{
			name: "AnUnreadTilingScreenIsAnError",
			setup: func(h *flowHarness) {
				h.parentOn("d2")
				h.flow.ReadTilingOutput = func(context.Context) (string, error) { return "", errors.New("kscreen broke") }
			},
			wantErr: "kscreen broke",
		},
		{
			name: "AMissingTilingOutputIsAnError",
			setup: func(h *flowHarness) {
				h.parentOn("d2")
				h.flow.ReadTilingOutput = func(context.Context) (string, error) { return "HDMI", nil }
			},
			wantErr: `KWin reports no output "HDMI"`,
		},
		{
			name: "NoPerDesktopTilingIsAnError",
			setup: func(h *flowHarness) {
				h.parentOn("d2")
				h.tiled = false
			},
			wantErr: "unsupported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newFlowHarness(t)
			tt.setup(h)

			plugin, err := h.flow.ArmDesktop(context.Background(), h.req)

			if tt.wantErr == "" && err != nil {
				t.Errorf("ArmDesktop() error = %v; want none", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("ArmDesktop() error = %v; want one holding %q", err, tt.wantErr)
			}
			if plugin != tt.wantPlugin {
				t.Errorf("ArmDesktop() = %q; want %q", plugin, tt.wantPlugin)
			}
			if !slices.Equal(h.arms, tt.wantArms) {
				t.Errorf("arm calls = %+v; want %+v", h.arms, tt.wantArms)
			}
		})
	}
}
