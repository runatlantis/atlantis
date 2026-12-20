// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"fmt"

	"go.yaml.in/yaml/v4"
)

// ValidateYAMLMappingKeys rejects null keys, which YAML v4 can silently skip
// when loading a mapping into a configuration struct with known fields enabled.
func ValidateYAMLMappingKeys(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind == yaml.ScalarNode && key.Tag == "!!null" {
				return fmt.Errorf("yaml: line %d: null mapping key", key.Line)
			}
		}
	}
	for _, child := range node.Content {
		if err := ValidateYAMLMappingKeys(child); err != nil {
			return err
		}
	}
	return nil
}
