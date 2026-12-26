package cloudinit

import (
	"bytes"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

type configAlias Config

// MarshalYAML implements the Marshaler interface of go.yaml.in/yaml/v3. It validates
// the config first.
//
// It returns that package's *yaml.Node, the only way to quote strings so that
// cloud-init reads them correctly. Other YAML packages, including gopkg.in/yaml.v3,
// also call this method but do not know the type and write its internal fields. With
// those, marshal the result of String instead.
func (c Config) MarshalYAML() (any, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	node, err := encodeNode(configAlias(c))
	if err != nil {
		return nil, err
	}
	if c.NoUsers {
		node.Style &^= yaml.FlowStyle // an otherwise empty mapping
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "users"},
			&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"})
	}
	return node, nil
}

// Render validates the config and returns a complete #cloud-config document.
func (c Config) Render() ([]byte, error) {
	out, err := yaml.Marshal(c)
	if err != nil {
		return nil, err
	}
	return append([]byte(Header), out...), nil
}

// String renders the config and returns it as a string.
func (c Config) String() (string, error) {
	out, err := c.Render()
	return string(out), err
}

// TrimmedYAML returns YAML text with surrounding whitespace removed.
func TrimmedYAML(data []byte) string {
	return strings.TrimSpace(string(data))
}

// yaml11Pattern matches strings that yaml.v3 writes unquoted but cloud-init's YAML
// 1.1 parser does not read as strings: merge and value keys, dates, and numbers.
var yaml11Pattern = regexp.MustCompile(`^(?:<<|=|[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:[Tt \t].*)?|[-+]?0[bx][0-9a-fA-F_]+|[-+]?(?:[0-9][0-9_]*\.|\.[0-9])[0-9_]*(?:[eE][-+]?[0-9]+)?)$`)

// encodeNode encodes value as a node tree that any YAML parser, including
// cloud-init's, reads back unchanged at any indentation. It turns the panics yaml
// raises for values it cannot encode, such as a func in Extra, into errors.
func encodeNode(value any) (node *yaml.Node, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			node, err = nil, fmt.Errorf("yaml marshal panic: %v", recovered)
		}
	}()

	// At the default indent of 4, yaml.v3 writes block scalars in lists that start
	// with a space or newline in a form that cannot be parsed back.
	var text bytes.Buffer
	encoder := yaml.NewEncoder(&text)
	encoder.SetIndent(2)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(text.Bytes(), &document); err == nil {
		quoteForYAML11(&document)
		return document.Content[0], nil
	}

	// yaml.v3 cannot parse the block scalars it writes for text that starts with a
	// tab. Flow style has no block scalars.
	flow, err := yaml.Marshal(struct {
		Value any `yaml:"value,flow"`
	}{value})
	if err != nil {
		return nil, err
	}
	var wrapper struct{ Value yaml.Node }
	if err := yaml.Unmarshal(flow, &wrapper); err != nil {
		return nil, err
	}
	quoteForYAML11(&wrapper.Value)
	clearFlowStyle(&wrapper.Value)
	return &wrapper.Value, nil
}

func clearFlowStyle(node *yaml.Node) {
	node.Style &^= yaml.FlowStyle
	for _, child := range node.Content {
		clearFlowStyle(child)
	}
}

// quoteForYAML11 changes only the scalars that a YAML 1.1 parser would misread or
// that would not survive another indentation.
func quoteForYAML11(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode {
		block := node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
		startsBlank := strings.TrimLeftFunc(node.Value, unicode.IsSpace) != node.Value
		switch tag := node.ShortTag(); {
		case tag == "!!float":
			if value := yaml11Float(node.Value); value != node.Value {
				node.Value, node.Tag = value, "" // the new form can be an integer
			}
		case tag == "!!merge", tag == "!!str" && (block && startsBlank || node.Style == 0 && yaml11Pattern.MatchString(node.Value)):
			node.Tag, node.Style = "!!str", yaml.DoubleQuotedStyle
		case tag == "!!str" && node.Style&yaml.SingleQuotedStyle != 0 && strings.Contains(node.Value, "'") &&
			(strings.Contains(node.Value, "{{") || strings.Contains(node.Value, "{%")):
			// Single quotes double every inner one, which breaks the template expression.
			// yaml.v3 uses double quotes where a literal block is not possible.
			node.Style = yaml.LiteralStyle
			if startsBlank {
				node.Style = yaml.DoubleQuotedStyle
			}
		}
	}
	for i, child := range node.Content {
		if child.ShortTag() == "!!merge" && node.Kind == yaml.MappingNode && i%2 == 0 && mergesAliases(node.Content[i+1]) {
			child.Tag = "" // yaml.v3 would write the tag out
			continue
		}
		quoteForYAML11(child)
	}
}

// mergesAliases reports whether the value of a "<<" key makes it a merge key. Only a
// yaml.Node supplied by the caller has aliases. Any other "<<" is taken as a Go string,
// so a caller's merge of only inline maps is written as an ordinary key.
func mergesAliases(value *yaml.Node) bool {
	return value.Kind == yaml.AliasNode || value.Kind == yaml.SequenceNode &&
		slices.ContainsFunc(value.Content, func(item *yaml.Node) bool { return item.Kind == yaml.AliasNode })
}

// goFloatPattern matches the exponent form Go writes, such as 1e+06.
var goFloatPattern = regexp.MustCompile(`^-?[0-9](?:\.[0-9]+)?e[-+][0-9]{2,}$`)

// yaml11Float rewrites floats in Go's exponent form, which YAML 1.1 reads as strings
// if they lack a decimal point. Whole numbers, such as those decoded from JSON, lose
// the exponent.
func yaml11Float(text string) string {
	if !goFloatPattern.MatchString(text) {
		return text
	}
	if value, err := strconv.ParseFloat(text, 64); err == nil && value == math.Trunc(value) && math.Abs(value) < 1e21 {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	if strings.Contains(text, ".") {
		return text
	}
	return strings.Replace(text, "e", ".0e", 1)
}
