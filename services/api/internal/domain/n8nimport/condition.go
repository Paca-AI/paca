package n8nimport

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
)

// fieldExpression matches an expression that only reads one field of the
// incoming item, such as ={{ $json.title }} or, after a webhook,
// ={{ $json.body.title }}.
var fieldExpression = regexp.MustCompile(`^=\{\{\s*\$json(?:\.body)?(?:\.(\w+)|\["(\w+)"\]|\['(\w+)'\])\s*\}\}$`)

// conditionTypes are the task fields a condition can read and the n8n value
// type each is compared as.
var conditionTypes = map[automationdom.Field]string{
	automationdom.FieldTitle:       "string",
	automationdom.FieldPriority:    "number",
	automationdom.FieldStoryPoints: "number",
	automationdom.FieldTag:         "array",
	automationdom.FieldStartDate:   "dateTime",
	automationdom.FieldDueDate:     "dateTime",
}

// v1Operations are the IF v1 operation names that changed in v2.
var v1Operations = map[string]string{
	"equal": "equals", "notEqual": "notEquals", "smaller": "lt", "smallerEqual": "lte",
	"larger": "gt", "largerEqual": "gte", "isEmpty": "empty", "isNotEmpty": "notEmpty",
}

func (n *sourceNode) ifNode() {
	var tree *automationdom.ConditionTree
	if n.version < 2 {
		tree = n.conditionsV1()
	} else {
		n.readConditionOptions()
		tree = n.conditions(n.params.object("conditions"))
	}
	n.becomeCondition([]automationdom.ConditionBranch{{Handle: "true", Label: "true", Tree: tree}})
	n.handles = []string{"true", automationdom.ElseHandle}
}

func (n *sourceNode) switchNode() {
	if mode := n.params.text("mode", "rules"); mode != "rules" {
		n.unsupported("only the rules mode is supported")
		return
	}
	options := n.readConditionOptions()
	fallback := options.take("fallbackOutput")
	if fallback != nil && fallback != "none" && fallback != "extra" {
		n.unsupported("its fallback must be none or an extra output")
	}
	options.take("renameFallbackOutput")
	if options.flag("allMatchingOutputs") {
		n.unsupported("Paca follows only the first matching output")
	}
	var branches []automationdom.ConditionBranch
	for i, rule := range n.params.object("rules").objects("values") {
		handle := fmt.Sprintf("output_%d", i+1)
		label := rule.text("outputKey", "")
		if rule.take("renameOutput") != true || label == "" {
			label = fmt.Sprint(i)
		}
		branches = append(branches, automationdom.ConditionBranch{Handle: handle, Label: label, Tree: n.conditions(rule.object("conditions"))})
		n.handles = append(n.handles, handle)
	}
	if len(branches) == 0 {
		n.unsupported("it has no rules")
	}
	if fallback == "extra" {
		n.handles = append(n.handles, automationdom.ElseHandle)
	}
	n.becomeCondition(branches)
}

// readConditionOptions reads the options IF and Switch share. How letter case
// is compared is also stored with each group of conditions, which is where n8n
// reads it from. Loose type conversion does not matter: a task's fields always
// have the right type.
func (n *sourceNode) readConditionOptions() *params {
	options := n.params.object("options")
	options.take("ignoreCase")
	options.take("looseTypeValidation")
	n.params.take("looseTypeValidation")
	return options
}

func (n *sourceNode) becomeCondition(branches []automationdom.ConditionBranch) {
	config := automationdom.ConditionConfig{Branches: branches}
	n.become(automationdom.KindCondition, automationdom.ConditionNodeType, config)
	// Reading it back applies the limits on the size of a condition.
	if err := json.Unmarshal(n.out.Config, &config); err != nil {
		n.unsupported("its conditions are not valid in Paca: %v", err)
	}
	n.warn("its conditions read the fields of the task in Paca, not the data n8n passes along")
}

func (n *sourceNode) conditions(group *params) *automationdom.ConditionTree {
	options := group.object("options")
	caseSensitive := options.flag("caseSensitive")
	for _, key := range []string{"leftValue", "typeValidation", "version"} {
		options.take(key)
	}
	var trees []automationdom.ConditionTree
	for _, c := range group.objects("conditions") {
		c.take("id")
		operator := c.object("operator")
		operator.take("name")
		operator.take("singleValue")
		operator.take("rightType")
		trees = append(trees, n.comparison(c.take("leftValue"), operator.text("type", ""), operator.text("operation", ""), c.take("rightValue"), caseSensitive)...)
	}
	return n.combine(group.text("combinator", "and"), trees)
}

func (n *sourceNode) conditionsV1() *automationdom.ConditionTree {
	group := n.params.object("conditions")
	var trees []automationdom.ConditionTree
	for _, kind := range []struct{ name, operation string }{
		{"string", "equal"}, {"number", "smaller"}, {"dateTime", "after"}, {"boolean", "equal"},
	} {
		for _, c := range group.objects(kind.name) {
			operation := c.text("operation", kind.operation)
			if renamed, ok := v1Operations[operation]; ok {
				operation = renamed
			}
			trees = append(trees, n.comparison(c.take("value1"), kind.name, operation, c.take("value2"), true)...)
		}
	}
	combinator := "and"
	if n.params.text("combineOperation", "all") == "any" {
		combinator = "or"
	}
	return n.combine(combinator, trees)
}

func (n *sourceNode) combine(combinator string, trees []automationdom.ConditionTree) *automationdom.ConditionTree {
	if combinator != "and" && combinator != "or" {
		n.unsupported("conditions cannot be combined with %q", combinator)
	}
	switch len(trees) {
	case 0:
		// Never left empty: Paca reads a branch without conditions as "always".
		n.unsupported("it has an output without conditions that Paca can check")
		return nil
	case 1:
		return &trees[0]
	default:
		return &automationdom.ConditionTree{Op: combinator, Children: trees}
	}
}

// comparison converts one n8n condition, or reports why it cannot and returns
// nothing. A task may have no story points or date, for which n8n and Paca
// disagree about some operators; those are built from ones they agree on.
func (n *sourceNode) comparison(left any, valueType, operation string, right any, caseSensitive bool) []automationdom.ConditionTree {
	text, _ := left.(string)
	match := fieldExpression.FindStringSubmatch(text)
	if match == nil {
		n.unsupported("the left side of a condition must be a single field such as {{ $json.title }}")
		return nil
	}
	field := automationdom.Field(match[1] + match[2] + match[3])
	wantType, ok := conditionTypes[field]
	if !ok {
		n.unsupported("the field %q is not one of title, importance, story_points, tags, start_date and due_date", field)
		return nil
	}
	if n.newInput {
		n.unsupported("it reads %q from the output of an earlier node, which Paca does not pass along", field)
		return nil
	}
	if valueType != wantType {
		n.unsupported("the field %q cannot be compared as %q", field, valueType)
		return nil
	}

	leaf := func(op automationdom.Operator, value any) automationdom.ConditionTree {
		return automationdom.ConditionTree{ConditionLeaf: &automationdom.ConditionLeaf{Field: field, Operator: op, Value: value}}
	}
	not := func(t automationdom.ConditionTree) automationdom.ConditionTree {
		return automationdom.ConditionTree{Op: "not", Children: []automationdom.ConditionTree{t}}
	}
	var tree automationdom.ConditionTree
	switch operation {
	case "empty":
		tree = leaf(automationdom.OpIsEmpty, nil)
	case "notEmpty":
		tree = leaf(automationdom.OpIsNotEmpty, nil)
	default:
		value, ok := conditionValue(wantType, right)
		if !ok {
			n.unsupported("the value compared with %q must be a fixed one of the same type; a date needs a time and an offset", field)
			return nil
		}
		if (wantType == "string" || wantType == "array") && !caseSensitive {
			n.unsupported("comparing %q without regard to letter case is not supported", field)
			return nil
		}
		switch wantType + " " + operation {
		case "string equals", "number equals", "dateTime equals":
			tree = leaf(automationdom.OpEquals, value)
		case "string notEquals", "dateTime notEquals":
			tree = leaf(automationdom.OpNotEquals, value)
		case "number notEquals":
			tree = not(leaf(automationdom.OpEquals, value))
		case "string contains", "array contains":
			tree = leaf(automationdom.OpContains, value)
		case "string notContains", "array notContains":
			tree = not(leaf(automationdom.OpContains, value))
		case "number gt", "dateTime after":
			tree = leaf(automationdom.OpGreaterThan, value)
		case "number lt", "dateTime before":
			tree = leaf(automationdom.OpLessThan, value)
		case "number gte", "dateTime afterOrEquals":
			tree = automationdom.ConditionTree{Op: "or", Children: []automationdom.ConditionTree{leaf(automationdom.OpGreaterThan, value), leaf(automationdom.OpEquals, value)}}
		case "number lte", "dateTime beforeOrEquals":
			tree = automationdom.ConditionTree{Op: "or", Children: []automationdom.ConditionTree{leaf(automationdom.OpLessThan, value), leaf(automationdom.OpEquals, value)}}
		default:
			n.unsupported("the operation %q on %q is not supported", operation, field)
			return nil
		}
	}
	if tree.ConditionLeaf != nil && tree.Validate() != nil {
		n.unsupported("the operation %q on %q is not supported", operation, field)
		return nil
	}
	return []automationdom.ConditionTree{tree}
}

func conditionValue(valueType string, value any) (any, bool) {
	s, isText := value.(string)
	switch valueType {
	case "number":
		if isText {
			value = json.Number(strings.TrimSpace(s))
		}
		f, ok := toNumber(value)
		return f, ok
	case "dateTime":
		t, ok := fixedTime(value)
		if !ok {
			return nil, false
		}
		return t.Format("2006-01-02T15:04:05.999999999Z07:00"), true
	default:
		return s, isText && s != "" && !isExpression(s)
	}
}
