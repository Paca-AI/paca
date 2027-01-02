// Package n8nimport converts one exported n8n workflow into the nodes and
// edges of a Paca automation.
//
// The file is untrusted data: nothing in it is executed, evaluated or
// requested. Only an allowlist of node types and parameters converts. Anything
// else is reported per node, and a workflow with such a report must not be
// imported, because a partial graph would behave differently from the original.
// Credentials and secret-looking values never reach the result; only the names
// of what has to be entered again do.
package n8nimport

import (
	"fmt"
	"slices"
	"strings"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

// Node is one n8n node and the Paca node it becomes. Kind and Type are empty
// when it cannot be converted.
type Node struct {
	bundledom.AutomationNode
	Name       string
	SourceType string
}

// Issue is a message about one n8n node, or about the whole workflow when Node
// is empty.
type Issue struct {
	Node    string `json:"node,omitempty"`
	Type    string `json:"type,omitempty"`
	Message string `json:"message"`
}

// Result is the converted workflow. It can be imported only when Unsupported
// is empty.
type Result struct {
	Name            string
	Nodes           []Node
	Edges           []bundledom.AutomationEdge
	Warnings        []Issue
	Unsupported     []Issue
	SecretsRequired []string
}

// positionScale spreads the nodes out: n8n's are about 100 wide and placed 200
// apart, the ones in the automation builder are 256 wide.
const positionScale = 1.6

// harmlessSettings are workflow settings that only affect how n8n stores or
// orders its own executions.
var harmlessSettings = map[string]bool{
	"timezone": true, "executionOrder": true, "callerPolicy": true, "availableInMCP": true, "binaryMode": true,
	"saveManualExecutions": true, "saveExecutionProgress": true,
	"saveDataErrorExecution": true, "saveDataSuccessExecution": true,
}

// node-level fields that describe the node rather than change what it does.
var descriptiveNodeFields = map[string]bool{
	"id": true, "name": true, "type": true, "typeVersion": true, "position": true, "parameters": true,
	"credentials": true, "webhookId": true, "notesInFlow": true,
	// These only matter with retryOnFail, which is reported itself.
	"maxTries": true, "waitBetweenTries": true,
}

type converter struct {
	res      *Result
	timezone string
	nodes    map[string]*sourceNode
	order    []*sourceNode
}

type sourceNode struct {
	c       *converter
	out     *Node
	version float64
	params  *params
	// handles maps an n8n output index to a Paca branch handle; nil for a node
	// with a single output.
	handles []string
	// newInput is set when $json may be the output of an HTTP Request or Edit
	// Fields node instead of the item the trigger started with.
	newInput bool
}

func (n *sourceNode) unsupported(format string, args ...any) {
	n.c.res.Unsupported = append(n.c.res.Unsupported, n.issue(format, args...))
}

func (n *sourceNode) warn(format string, args ...any) {
	n.c.res.Warnings = append(n.c.res.Warnings, n.issue(format, args...))
}

func (n *sourceNode) issue(format string, args ...any) Issue {
	return Issue{Node: n.out.Name, Type: n.out.SourceType, Message: fmt.Sprintf(format, args...)}
}

// secret records a value that was left out and has to be entered again.
func (n *sourceNode) secret(what string) {
	name := n.out.Name + ": " + what
	if !slices.Contains(n.c.res.SecretsRequired, name) {
		n.c.res.SecretsRequired = append(n.c.res.SecretsRequired, name)
	}
}

// Convert reads an n8n workflow export. The error is for a file that is not a
// workflow at all; what a workflow has that Paca cannot do is in
// Result.Unsupported.
func Convert(data []byte) (*Result, error) {
	if len(data) > bundledom.MaxFileBytes {
		return nil, &bundledom.Error{Msg: fmt.Sprintf("file is %d bytes, over the %d-byte limit", len(data), bundledom.MaxFileBytes)}
	}
	raw, err := bundledom.DecodeStrictJSON(data)
	if err != nil {
		return nil, err
	}
	workflow, ok := raw.(map[string]any)
	if !ok {
		return nil, &bundledom.Error{Msg: "an n8n workflow must be a JSON object"}
	}
	list, ok := workflow["nodes"].([]any)
	if !ok || len(list) == 0 {
		return nil, &bundledom.Error{Path: "nodes", Msg: "must be a non-empty array; is this an n8n workflow export?"}
	}
	connections, ok := workflow["connections"].(map[string]any)
	if !ok {
		return nil, &bundledom.Error{Path: "connections", Msg: "must be an object; is this an n8n workflow export?"}
	}

	name, _ := workflow["name"].(string)
	c := &converter{res: &Result{Name: strings.TrimSpace(name)}, nodes: make(map[string]*sourceNode, len(list))}
	c.readWorkflowFields(workflow)
	if err := c.readNodes(list); err != nil {
		return nil, err
	}
	links := c.readConnections(connections)
	c.markNewInput(links)
	hasTrigger := false
	for _, n := range c.order {
		n.convert()
		hasTrigger = hasTrigger || n.out.Kind == string(automationdom.KindTrigger)
		c.res.Nodes = append(c.res.Nodes, *n.out)
	}
	if !hasTrigger {
		c.res.Unsupported = append(c.res.Unsupported, Issue{Message: "the workflow has no trigger that Paca supports"})
	}
	c.addEdges(links)
	return c.res, nil
}

func (c *converter) readWorkflowFields(workflow map[string]any) {
	warn := func(format string, args ...any) {
		c.res.Warnings = append(c.res.Warnings, Issue{Message: fmt.Sprintf(format, args...)})
	}
	settings, _ := workflow["settings"].(map[string]any)
	if tz, _ := settings["timezone"].(string); tz != "" && tz != "DEFAULT" {
		c.timezone = tz
	}
	for _, key := range sortedKeys(settings) {
		if !harmlessSettings[key] && !isBlank(settings[key]) {
			warn("workflow setting %q is not imported", key)
		}
	}
	if !isBlank(workflow["pinData"]) {
		warn("pinned test data is not imported")
	}
	if !isBlank(workflow["staticData"]) {
		warn("static data is not imported")
	}
}

func (c *converter) readNodes(list []any) error {
	for i, item := range list {
		path := fmt.Sprintf("nodes[%d]", i)
		m, ok := item.(map[string]any)
		if !ok {
			return &bundledom.Error{Path: path, Msg: "must be an object"}
		}
		name, _ := m["name"].(string)
		nodeType, _ := m["type"].(string)
		if name == "" || nodeType == "" {
			return &bundledom.Error{Path: path, Msg: "needs a name and a type"}
		}
		if c.nodes[name] != nil {
			return &bundledom.Error{Path: path + ".name", Msg: fmt.Sprintf("duplicate node name %q", name)}
		}
		if nodeType == "n8n-nodes-base.stickyNote" {
			c.res.Warnings = append(c.res.Warnings, Issue{Node: name, Type: nodeType, Message: "sticky notes are not imported"})
			continue
		}
		n := &sourceNode{c: c, out: &Node{Name: name, SourceType: nodeType}}
		n.out.Key = fmt.Sprintf("node-%d", i+1)
		n.version = 1
		if v, ok := toNumber(m["typeVersion"]); ok {
			n.version = v
		}
		if pos, ok := m["position"].([]any); ok && len(pos) == 2 {
			x, _ := toNumber(pos[0])
			y, _ := toNumber(pos[1])
			n.out.PosX, n.out.PosY = x*positionScale, y*positionScale
		}
		parameters, _ := m["parameters"].(map[string]any)
		n.params = newParams(n, parameters, "")
		n.readNodeFields(m)
		c.nodes[name] = n
		c.order = append(c.order, n)
	}
	return nil
}

func (n *sourceNode) readNodeFields(m map[string]any) {
	for _, key := range sortedKeys(m) {
		switch value := m[key]; {
		case descriptiveNodeFields[key] || isBlank(value):
		case key == "notes":
			n.warn("its notes are not imported")
		case key == "disabled":
			n.unsupported("the node is disabled; remove it or enable it in n8n first")
		case key == "onError" && value == "stopWorkflow":
		default:
			n.unsupported("node setting %q has no equivalent in Paca", key)
		}
	}
}

// link is one n8n connection between two known nodes.
type link struct {
	from, to *sourceNode
	output   int
}

func (c *converter) readConnections(connections map[string]any) []link {
	var links []link
	bad := func(node, format string, args ...any) {
		issue := Issue{Node: node, Message: fmt.Sprintf(format, args...)}
		if n := c.nodes[node]; n != nil {
			issue.Type = n.out.SourceType
		}
		c.res.Unsupported = append(c.res.Unsupported, issue)
	}
	for _, source := range sortedKeys(connections) {
		from := c.nodes[source]
		if from == nil {
			if !isBlank(connections[source]) {
				bad(source, "a connection starts at a node that is not in the workflow")
			}
			continue
		}
		byType, ok := connections[source].(map[string]any)
		if !ok {
			bad(source, "its connections are malformed")
			continue
		}
		for _, kind := range sortedKeys(byType) {
			if isBlank(byType[kind]) {
				continue
			}
			outputs, ok := byType[kind].([]any)
			if kind != "main" || !ok {
				bad(source, "connection type %q is not supported", kind)
				continue
			}
			for output, targets := range outputs {
				if targets == nil {
					continue
				}
				list, ok := targets.([]any)
				if !ok {
					bad(source, "its connections are malformed")
					continue
				}
				for _, item := range list {
					target, _ := item.(map[string]any)
					name, _ := target["node"].(string)
					input, validInput := toNumber(target["index"])
					to := c.nodes[name]
					switch {
					case to == nil:
						bad(source, "it connects to %q, which is not in the workflow", name)
					case target["type"] != "main" || (target["index"] != nil && !validInput) || input != 0:
						bad(source, "its connection to %q uses an input Paca does not have", name)
					default:
						links = append(links, link{from: from, to: to, output: output})
					}
				}
			}
		}
	}
	return links
}

// markNewInput marks every node downstream of an HTTP Request or Edit Fields
// node, where $json no longer is what the trigger started with.
func (c *converter) markNewInput(links []link) {
	next := make(map[*sourceNode][]*sourceNode)
	for _, l := range links {
		next[l.from] = append(next[l.from], l.to)
	}
	var queue []*sourceNode
	for _, n := range c.order {
		if n.out.SourceType == typeHTTPRequest || n.out.SourceType == typeSet {
			queue = append(queue, next[n]...)
		}
	}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if n.newInput {
			continue
		}
		n.newInput = true
		queue = append(queue, next[n]...)
	}
}

func (c *converter) addEdges(links []link) {
	incoming := make(map[*sourceNode]int)
	for _, l := range links {
		if l.from.out.Kind == "" || l.to.out.Kind == "" {
			continue // the node itself is already reported
		}
		edge := bundledom.AutomationEdge{From: l.from.out.Key, To: l.to.out.Key}
		switch {
		case l.from.handles == nil && l.output == 0:
		case l.output < len(l.from.handles):
			edge.SourceHandle = l.from.handles[l.output]
		default:
			l.from.unsupported("output %d, connected to %q, does not exist in Paca", l.output+1, l.to.out.Name)
			continue
		}
		c.res.Edges = append(c.res.Edges, edge)
		incoming[l.to]++
	}
	for _, n := range c.order {
		if incoming[n] > 1 {
			n.warn("more than one node leads here; Paca runs it once per run, n8n once for each input")
		}
	}
}
