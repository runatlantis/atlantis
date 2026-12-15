// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package testing_test

import (
	"testing"

	atesting "github.com/runatlantis/atlantis/testing"
	"github.com/stretchr/testify/require"
)

func TestDeepCopyIsolatesNestedValues(t *testing.T) {
	type child struct {
		Name string
	}
	type fixture struct {
		Pointer *child
		Slice   []child
		Map     map[string]*child
		Value   any
	}
	original := fixture{
		Pointer: &child{Name: "pointer"},
		Slice:   []child{{Name: "slice"}},
		Map:     map[string]*child{"key": {Name: "map"}},
		Value:   &child{Name: "interface"},
	}
	cloned := atesting.DeepCopy(t, original).(fixture)
	cloned.Pointer.Name = "changed"
	cloned.Slice[0].Name = "changed"
	cloned.Map["key"].Name = "changed"
	cloned.Value.(*child).Name = "changed"

	require.Equal(t, "pointer", original.Pointer.Name)
	require.Equal(t, "slice", original.Slice[0].Name)
	require.Equal(t, "map", original.Map["key"].Name)
	require.Equal(t, "interface", original.Value.(*child).Name)
}
