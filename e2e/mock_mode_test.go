// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestE2EMode(t *testing.T) {
	t.Setenv("E2E_MODE", "")
	if e2eMode() != modeLive || isMock() {
		t.Fatalf("expected live by default, got %q", e2eMode())
	}
	t.Setenv("E2E_MODE", modeMock)
	if !isMock() {
		t.Fatal("expected mock mode")
	}
}

func TestMutateContentPerMode(t *testing.T) {
	plain := TestCase{}
	withJSON := TestCase{MutateContent: "live", MockMutateContent: "mock"}

	t.Setenv("E2E_MODE", modeLive)
	if plain.mutateContent() != defaultMutateContent || withJSON.mutateContent() != "live" {
		t.Fatal("live mode must use the live content")
	}
	t.Setenv("E2E_MODE", modeMock)
	if plain.mutateContent() != mockDefaultMutateContent || withJSON.mutateContent() != "mock" {
		t.Fatal("mock mode must use the mock content")
	}
}

func TestActiveCasesMockSkipsLiveOnly(t *testing.T) {
	t.Setenv("E2E_OPT_IN", "1")
	t.Setenv("E2E_MODE", modeMock)
	for _, tc := range activeCases() {
		if tc.LiveOnly {
			t.Fatalf("live-only case %q must not run in mock mode", tc.Name)
		}
		if tc.VCS == VCSGitLab {
			t.Fatalf("gitlab case %q must not run in mock mode", tc.Name)
		}
	}
	if len(activeCases()) == 0 {
		t.Fatal("expected mock mode to run some cases")
	}
}
