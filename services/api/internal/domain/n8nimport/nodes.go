package n8nimport

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

const (
	typeSchedule    = "n8n-nodes-base.scheduleTrigger"
	typeWebhook     = "n8n-nodes-base.webhook"
	typeIf          = "n8n-nodes-base.if"
	typeSwitch      = "n8n-nodes-base.switch"
	typeWait        = "n8n-nodes-base.wait"
	typeHTTPRequest = "n8n-nodes-base.httpRequest"
	typeSet         = "n8n-nodes-base.set"
)

// converters holds the supported node types and the major versions of each
// whose parameters are known.
var converters = map[string]struct {
	minVersion, maxVersion float64
	convert                func(*sourceNode)
}{
	typeSchedule:    {1, 2, (*sourceNode).schedule},
	typeWebhook:     {1, 3, (*sourceNode).webhook},
	typeIf:          {1, 3, (*sourceNode).ifNode},
	typeSwitch:      {3, 4, (*sourceNode).switchNode},
	typeWait:        {1, 2, (*sourceNode).wait},
	typeHTTPRequest: {3, 5, (*sourceNode).httpRequest},
	typeSet:         {3, 4, (*sourceNode).set},
}

func (n *sourceNode) convert() {
	known, ok := converters[n.out.SourceType]
	if !ok {
		n.unsupported("this node type has no equivalent in Paca")
		return
	}
	if n.version < known.minVersion || n.version >= known.maxVersion {
		n.unsupported("version %g of this node is not supported", n.version)
		return
	}
	known.convert(n)
	n.params.finish()
}

func (n *sourceNode) become(kind automationdom.Kind, nodeType string, config any) {
	data, err := json.Marshal(config)
	if err != nil {
		n.unsupported("its configuration cannot be stored")
		return
	}
	n.out.Kind, n.out.Type, n.out.Config = string(kind), nodeType, data
}

// fixedText reads a fixed string that Paca would treat as a template: n8n
// leaves "{{ }}" in such a string alone, Paca fills it in.
func (p *params) fixedText(key string) string {
	s := p.text(key, "")
	if strings.Contains(s, "{{") {
		p.node.unsupported("parameter %q contains \"{{\", which Paca would replace", p.path+key)
		return ""
	}
	return s
}

func (n *sourceNode) schedule() {
	expression := ""
	switch rules := n.params.object("rule").objects("interval"); len(rules) {
	case 0:
		expression = n.cronExpression(newParams(n, nil, ""))
	case 1:
		expression = n.cronExpression(rules[0])
	default:
		n.unsupported("it has %d schedules; a Paca cron trigger has one", len(rules))
	}
	if policy := n.params.text("misfirePolicy", "skip"); policy != "skip" {
		n.unsupported("running missed executions is not supported")
	}
	if expression != "" {
		if _, _, err := automationdom.ParseCron(expression, n.c.timezone); err != nil {
			n.unsupported("Paca cannot read its schedule: %v", err)
		}
	}
	if n.c.timezone == "" {
		n.warn("the workflow sets no time zone, so the schedule runs in the time zone of the Paca server")
	}
	n.become(automationdom.KindTrigger, string(automationdom.TriggerCron), automationdom.TriggerConfig{
		CronExpression: expression, Timezone: n.c.timezone,
	})
	n.warn("choose a target task before activation if the steps after it work on a task")
}

// cronExpression returns the five-field expression of one n8n schedule rule, or
// "" after reporting why there is none. An interval that does not divide its
// period evenly has none: n8n counts the time since the last run instead.
func (n *sourceNode) cronExpression(rule *params) string {
	every := func(key string, fallback, period int) string {
		size := rule.whole(key, fallback)
		switch {
		case size == 1:
			return "*"
		case size < 1 || size > period || period%size != 0:
			n.unsupported("an interval of %d cannot be written as a cron expression", size)
			return "*"
		default:
			return fmt.Sprintf("*/%d", size)
		}
	}
	at := func(key string, fallback int) int {
		if rule.values[key] == nil {
			n.warn("parameter %q is not set; n8n picks a value, Paca uses %d", key, fallback)
		}
		return rule.whole(key, fallback)
	}
	single := func(key string) {
		if size := rule.whole(key, 1); size != 1 {
			n.unsupported("an interval of %d cannot be written as a cron expression", size)
		}
	}
	switch field := rule.text("field", "days"); field {
	case "minutes":
		return every("minutesInterval", 5, 60) + " * * * *"
	case "hours":
		hours := every("hoursInterval", 1, 24)
		return fmt.Sprintf("%d %s * * *", at("triggerAtMinute", 0), hours)
	case "days":
		single("daysInterval")
		return fmt.Sprintf("%d %d * * *", at("triggerAtMinute", 0), at("triggerAtHour", 0))
	case "weeks":
		single("weeksInterval")
		return fmt.Sprintf("%d %d * * %s", at("triggerAtMinute", 0), at("triggerAtHour", 0), n.weekdays(rule))
	case "months":
		months := every("monthsInterval", 1, 12)
		return fmt.Sprintf("%d %d %d %s *", at("triggerAtMinute", 0), at("triggerAtHour", 0), at("triggerAtDayOfMonth", 1), months)
	case "cronExpression":
		fields := strings.Fields(rule.text("expression", ""))
		if len(fields) == 6 && fields[0] == "0" {
			fields = fields[1:]
		}
		if len(fields) != 5 {
			n.unsupported("its cron expression must have five fields, or six starting with 0 seconds")
			return ""
		}
		return strings.Join(fields, " ")
	default:
		n.unsupported("a schedule by %q is not supported", field)
		return ""
	}
}

func (n *sourceNode) weekdays(rule *params) string {
	value := rule.take("triggerAtDay")
	if value == nil {
		return "0"
	}
	list, ok := value.([]any)
	if !ok {
		n.unsupported("parameter \"triggerAtDay\" has an unexpected shape")
		return "*"
	}
	if len(list) == 0 {
		return "*"
	}
	days := make([]string, len(list))
	for i, item := range list {
		day, ok := toNumber(item)
		if !ok || day != math.Trunc(day) || day < 0 || day > 6 {
			n.unsupported("parameter \"triggerAtDay\" must list days from 0 to 6")
			return "*"
		}
		days[i] = fmt.Sprint(int(day))
	}
	return strings.Join(days, ",")
}

func (n *sourceNode) webhook() {
	if method := n.params.text("httpMethod", "GET"); method != "POST" {
		n.unsupported("it listens for %s; a Paca API trigger is called with POST", method)
	}
	if mode := n.params.text("responseMode", "onReceived"); mode != "onReceived" {
		n.unsupported("it answers with the result of the workflow; a Paca API trigger answers immediately")
	}
	n.params.text("path", "")
	n.params.text("authentication", "none")
	n.params.object("options")
	n.become(automationdom.KindTrigger, string(automationdom.TriggerAPITrigger), automationdom.TriggerConfig{})
	n.secret("API trigger token")
	n.warn("callers must switch to the URL and token of the Paca API trigger; the request body is not read")
	n.warn("choose a target task before activation if the steps after it work on a task")
}

func (n *sourceNode) wait() {
	if resume := n.params.text("resume", "timeInterval"); resume != "timeInterval" {
		n.unsupported("only waiting for a time interval is supported")
		return
	}
	amount, unit := 5, "seconds"
	if n.version == 1 {
		amount, unit = 1, "hours"
	}
	amount, unit = n.params.whole("amount", amount), n.params.text("unit", unit)
	seconds := map[string]int{"seconds": 1, "minutes": 60, "hours": 60 * 60, "days": 24 * 60 * 60}[unit]
	// The upper bound keeps the minutes well inside what the pause can add to a date.
	if seconds == 0 || amount < 1 || amount > 10*365*24*60*60/seconds || amount*seconds%60 != 0 {
		n.unsupported("Paca waits whole minutes, for at least one")
		return
	}
	minutes := amount * seconds / 60
	n.become(automationdom.KindAction, string(automationdom.ActionWait), automationdom.ActionConfig{WaitMinutes: &minutes})
}

func (n *sourceNode) set() {
	if mode := n.params.text("mode", "manual"); mode != "manual" {
		n.unsupported("only manual mapping is supported")
		return
	}
	// These choose what $json looks like afterwards. Paca has no such item, and
	// reading $json after this node is reported where it happens.
	for _, key := range []string{"options", "include", "includeOtherFields", "includeFields", "excludeFields"} {
		n.params.take(key)
	}
	type assignment struct {
		name  string
		value any
	}
	var assignments []assignment
	if n.version >= 3.3 {
		for _, a := range n.params.object("assignments").objects("assignments") {
			a.take("id")
			a.take("type")
			assignments = append(assignments, assignment{a.text("name", ""), a.take("value")})
		}
	} else {
		for _, f := range n.params.object("fields").objects("values") {
			assignments = append(assignments, assignment{f.text("name", ""), f.take(f.text("type", "stringValue"))})
		}
	}
	if len(assignments) == 0 {
		n.unsupported("it sets no fields")
	}
	var update automationdom.TaskFieldUpdate
	seen := make(map[string]bool, len(assignments))
	for _, a := range assignments {
		if seen[a.name] {
			n.unsupported("it sets the field %q twice", a.name)
			continue
		}
		seen[a.name] = true
		if s, ok := a.value.(string); ok && isExpression(s) {
			n.unsupported("the value of the field %q uses an expression", a.name)
			continue
		}
		n.setField(&update, a.name, a.value)
	}
	n.become(automationdom.KindAction, string(automationdom.ActionUpdateTask), automationdom.ActionConfig{Update: &update})
	n.warn("it updates the fields of the task in Paca, not only of the data passed on")
}

func (n *sourceNode) setField(update *automationdom.TaskFieldUpdate, name string, value any) {
	ok := false
	switch automationdom.Field(name) {
	case automationdom.FieldTitle:
		update.Title, ok = value.(string)
		ok = ok && strings.TrimSpace(update.Title) != "" && !strings.Contains(update.Title, "{{")
	case automationdom.FieldPriority:
		update.Importance, ok = wholeNumber(value)
	case automationdom.FieldStoryPoints:
		update.StoryPoints, ok = wholeNumber(value)
	case automationdom.FieldTag:
		update.Tags, ok = textList(value)
	case automationdom.FieldStartDate:
		update.StartDate, ok = fixedTime(value)
	case automationdom.FieldDueDate:
		update.DueDate, ok = fixedTime(value)
	default:
		n.unsupported("the field %q is not one of title, importance, story_points, tags, start_date and due_date", name)
		return
	}
	if !ok {
		n.unsupported("the value of the field %q is not one Paca can store", name)
	}
}

func wholeNumber(value any) (*int, bool) {
	if s, ok := value.(string); ok {
		value = json.Number(strings.TrimSpace(s))
	}
	f, ok := toNumber(value)
	if !ok || f != math.Trunc(f) || f < 0 || f > math.MaxInt32 {
		return nil, false
	}
	whole := int(f)
	return &whole, true
}

// textList reads a list of strings, which n8n stores as a list or as its JSON.
func textList(value any) ([]string, bool) {
	if s, ok := value.(string); ok {
		decoded, err := bundledom.DecodeStrictJSON([]byte(s))
		if err != nil {
			return nil, false
		}
		value = decoded
	}
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return nil, false
	}
	texts := make([]string, len(list))
	for i, item := range list {
		if texts[i], ok = item.(string); !ok || strings.TrimSpace(texts[i]) == "" {
			return nil, false
		}
	}
	return texts, true
}

// fixedTime accepts only a time with an offset: n8n reads one without in the
// time zone of the workflow, Paca in UTC.
func fixedTime(value any) (*time.Time, bool) {
	s, _ := value.(string)
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	return &t, err == nil
}
