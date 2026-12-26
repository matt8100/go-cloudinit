package cloudinit

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

type configAlias Config

// MarshalYAML implements yaml.Marshaler.
func (c Config) MarshalYAML() (any, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c.node()
}

// Render validates the config and returns a complete #cloud-config document.
func (c Config) Render() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	node, err := c.node()
	if err != nil {
		return nil, err
	}
	out, err := yaml.Marshal(node)
	if err != nil {
		return nil, err
	}
	return []byte(Header + string(out)), nil
}

// String renders the config and returns it as a string.
func (c Config) String() (string, error) {
	out, err := c.Render()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// TrimmedYAML returns YAML text with surrounding whitespace removed.
func TrimmedYAML(data []byte) string {
	return strings.TrimSpace(string(data))
}

func (c Config) node() (*yaml.Node, error) {
	node, err := portableNode(configAlias(c))
	if err != nil {
		return nil, err
	}
	if c.NoUsers {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "users"},
			&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"})
	}
	return node, nil
}

// yaml11NumberPattern matches strings that YAML 1.1 reads as numbers but
// yaml.v3 leaves unquoted.
var yaml11NumberPattern = regexp.MustCompile(`^[-+]?(\.[0-9][0-9_]*([eE][-+][0-9]+)?|0b[01_]+|0x[0-9a-fA-F_]+)$`)

// portableNode encodes value as a YAML node that cloud-init's YAML 1.1 parser
// reads back unchanged, at any nesting depth and indentation.
func portableNode(value any) (*yaml.Node, error) {
	// Flow style never uses block scalars, whose indentation indicators
	// yaml.v3 gets wrong, so this intermediate form can always be parsed.
	out, err := safeYAMLMarshal(struct {
		Value any `yaml:"value,flow"`
	}{value})
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(out, &doc); err != nil {
		return nil, fmt.Errorf("re-read rendered yaml: %w", err)
	}
	node := doc.Content[0].Content[1]
	setPortableStyle(node)
	return node, nil
}

// setPortableStyle switches collections to block style and picks a style for
// each string that YAML 1.1 parsers read back unchanged.
func setPortableStyle(node *yaml.Node) {
	switch {
	case node.Kind != yaml.ScalarNode:
		node.Style &^= yaml.FlowStyle
	case node.Value == "=" || node.Value == "<<":
		// Special types in YAML 1.1.
		node.Tag = "!!str"
		node.Style = yaml.DoubleQuotedStyle
	case node.Tag == "!!float" && !strings.Contains(node.Value, "."):
		// YAML 1.1 reads 1e+06 as a string, but 1.0e+06 as a float.
		node.Value = strings.Replace(node.Value, "e", ".0e", 1)
	case node.Tag != "!!str":
	case yaml11NumberPattern.MatchString(node.Value):
		node.Style = yaml.DoubleQuotedStyle
	case strings.Contains(node.Value, "\n"):
		// A block scalar that starts with whitespace or a line break needs an
		// indentation indicator, which yaml.v3 gets wrong inside sequences.
		node.Style = yaml.LiteralStyle
		if startsWithSpaceOrBreak(node.Value) {
			node.Style = yaml.DoubleQuotedStyle
		}
	case node.Style&yaml.SingleQuotedStyle != 0:
		// Possibly only quoted because of the flow context.
		node.Style = 0
	}
	for _, child := range node.Content {
		setPortableStyle(child)
	}
}

func startsWithSpaceOrBreak(s string) bool {
	first, _ := utf8.DecodeRuneInString(s)
	return strings.ContainsRune(" \r\n\u0085\u2028\u2029", first)
}

func safeYAMLMarshal(value any) (out []byte, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("yaml marshal panic: %v", recovered)
		}
	}()
	return yaml.Marshal(value)
}
