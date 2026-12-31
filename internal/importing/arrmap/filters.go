package arrmap

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/platform/language"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

// FilterNames reads what an *Arr's filter names by its own id.
type FilterNames struct {
	Tags map[int64]string
	// Profile is the quality profile here for the *Arr's; nil when none corresponds.
	Profile func(arrProfileID int64) *int64
}

// listFilterTypes are the *Arr lists whose filters have a list here; the others belong to history, queue or calendar.
var listFilterTypes = []string{"series", "seriesIndex", "movieIndex", "artist", "artistIndex"}

// ListsItems reports whether a filter was saved in a list that has one here.
func ListsItems(filter arrimport.CustomFilter) bool {
	return slices.Contains(listFilterTypes, filter.Type)
}

// filterFields are the *Arrs' filter keys by the field that means the same here.
var filterFields = map[string]string{
	"title": "title", "sortTitle": "title", "artistName": "name", "sortName": "name", "year": "year", "monitored": "monitored",
	"genres": "genre", "tags": "tag", "network": "network", "studio": "studio", "originalLanguage": "original_language", "status": "status",
	"seriesType": "series_type", "sizeOnDisk": "size_mb", "qualityProfileId": "profile", "path": "path",
	"nextAiring": "next_airing", "previousAiring": "previous_airing",
}

// The rule types, by the kind of field they are used on; a list field "contains" one whole entry.
var (
	textRules   = map[string]string{"contains": "contains", "notContains": "not_contains", "equal": "is", "notEqual": "is_not", "startsWith": "starts_with"}
	listRules   = map[string]string{"contains": "is", "notContains": "is_not", "equal": "is", "notEqual": "is_not"}
	numberRules = map[string]string{
		"equal": "eq", "notEqual": "ne", "greaterThan": "gt", "greaterThanOrEqual": "ge", "lessThan": "lt", "lessThanOrEqual": "le",
	}
)

// The *Arrs' rules on a date: a day, or a time span around now.
var (
	dayRules  = map[string]string{"lessThan": "before", "greaterThan": "after"}
	spanRules = map[string]string{"inNext": "in_next", "notInNext": "not_in_next", "inLast": "in_last", "notInLast": "not_in_last"}
	// spanDays is how many days one of the *Arrs' time units is; anything shorter than a day has no counterpart.
	spanDays = map[string]float64{"days": 1, "weeks": 7, "months": 30, "years": 365}
)

// statusWords are the *Arrs' status values that are spelled differently here.
var statusWords = map[string]string{"inCinemas": "in_cinemas"}

// ConvertFilter reads an *Arr's saved filter as conditions on a list here that takes fields. missing names the rules with
// no counterpart; a filter that lacks one would show more than its name says, so then there are no conditions.
func ConvertFilter(filter arrimport.CustomFilter, fields map[string]listfilter.Field, names FilterNames) (conditions []listfilter.Condition, missing []string) {
	if !ListsItems(filter) {
		return nil, []string{filter.Type}
	}
	for _, rule := range filter.Filters {
		converted, ok := convertRule(rule, fields, names)
		if !ok {
			missing = append(missing, rule.Key)
			continue
		}
		conditions = append(conditions, converted...)
	}
	if len(missing) > 0 || len(conditions) == 0 {
		return nil, missing
	}
	return conditions, nil
}

// convertRule is one rule as conditions; several values mean "any of", which only a negated rule can say here.
func convertRule(rule arrimport.CustomFilterRule, fields map[string]listfilter.Field, names FilterNames) ([]listfilter.Condition, bool) {
	name := filterFields[rule.Key]
	field, known := fields[name]
	if known && field.Kind == listfilter.Date {
		condition, ok := dateCondition(name, rule)
		return []listfilter.Condition{condition}, ok
	}
	values := ruleValues(rule.Value)
	negated := rule.Type == "notContains" || rule.Type == "notEqual"
	if !known || len(values) == 0 || (len(values) > 1 && !negated) {
		return nil, false
	}
	var rules map[string]string
	switch {
	case field.Kind == listfilter.Number:
		rules = numberRules
	case field.Kind == listfilter.Bool:
		rules = map[string]string{"equal": "is", "notEqual": "is"}
	case field.Kind == listfilter.Enum, name == "genre", name == "tag", name == "original_language":
		rules = listRules
	default:
		rules = textRules
	}
	op, known := rules[rule.Type]
	if !known {
		return nil, false
	}
	conditions := make([]listfilter.Condition, 0, len(values))
	for _, value := range values {
		here, ok := ruleValue(name, value, names)
		if !ok {
			return nil, false
		}
		if field.Kind == listfilter.Bool && negated {
			here = strconv.FormatBool(here != "true")
		}
		conditions = append(conditions, listfilter.Condition{Field: name, Op: op, Value: here})
	}
	// The list's own reading of a filter is the last word on whether it can be kept.
	encoded, err := json.Marshal(conditions)
	if err != nil {
		return nil, false
	}
	_, err = listfilter.Parse(string(encoded), fields)
	return conditions, err == nil
}

// dateCondition reads a date rule: its value is a day, or for a span {"time": unit, "value": count}.
func dateCondition(name string, rule arrimport.CustomFilterRule) (listfilter.Condition, bool) {
	raw := rule.Value
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		if len(list) != 1 {
			return listfilter.Condition{}, false
		}
		raw = list[0]
	}
	if op, relative := spanRules[rule.Type]; relative {
		var span struct {
			Time  string      `json:"time"`
			Value json.Number `json:"value"`
		}
		if json.Unmarshal(raw, &span) != nil {
			return listfilter.Condition{}, false
		}
		count, err := span.Value.Float64()
		unit, known := spanDays[span.Time]
		return listfilter.Condition{Field: name, Op: op, Value: strconv.Itoa(int(count * unit))}, err == nil && known && count >= 0
	}
	var day string
	op, known := dayRules[rule.Type]
	if !known || json.Unmarshal(raw, &day) != nil || len(day) < len(time.DateOnly) {
		return listfilter.Condition{}, false
	}
	_, err := time.Parse(time.DateOnly, day[:len(time.DateOnly)])
	return listfilter.Condition{Field: name, Op: op, Value: day[:len(time.DateOnly)]}, err == nil
}

// ruleValue is one value of a rule as the field here spells it; false when nothing here corresponds.
func ruleValue(field, value string, names FilterNames) (string, bool) {
	switch field {
	case "tag":
		id, err := strconv.ParseInt(value, 10, 64)
		label := names.Tags[id]
		return label, err == nil && label != ""
	case "profile":
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || names.Profile == nil {
			return "", false
		}
		profile := names.Profile(id)
		if profile == nil {
			return "", false
		}
		return strconv.FormatInt(*profile, 10), true
	case "size_mb":
		bytes, err := strconv.ParseFloat(value, 64)
		return strconv.FormatFloat(bytes/(1<<20), 'f', -1, 64), err == nil
	case "original_language":
		code := language.Code(value)
		return code, code != ""
	case "status":
		if word, spelled := statusWords[value]; spelled {
			return word, true
		}
	}
	return value, strings.TrimSpace(value) != ""
}

// ruleValues are a rule's values as text; nil for one that is neither a value nor a list of them (a relative date).
func ruleValues(raw json.RawMessage) []string {
	var list []any
	if json.Unmarshal(raw, &list) != nil {
		var one any
		if json.Unmarshal(raw, &one) != nil {
			return nil
		}
		list = []any{one}
	}
	values := make([]string, 0, len(list))
	for _, entry := range list {
		switch value := entry.(type) {
		case string:
			values = append(values, value)
		case bool:
			values = append(values, strconv.FormatBool(value))
		case float64:
			values = append(values, strconv.FormatFloat(value, 'f', -1, 64))
		default:
			return nil
		}
	}
	return values
}
