package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"

	"github.com/robfig/cron/v3"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// scheduleCronParser matches internal/jobs' five-field parser so a cadence accepted here parses there; duplicated because the packages share no dependency edge (architecture section 2).
var scheduleCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// ADR-59: each task's cadence and enabled flag live in settings.db (policy, ADR-25), keyed dynamically because the task set belongs to jobs.TaskRegistry.
func scheduleCadenceKey(taskKey string) string { return "schedule." + taskKey + ".cadence" }
func scheduleEnabledKey(taskKey string) string { return "schedule." + taskKey + ".enabled" }

// maxScheduleCadences bounds how many schedules one task may be given.
const maxScheduleCadences = 12

// CadenceStartup is the schedule that fires once when Solarr starts; it is stored apart from the timed ones.
const CadenceStartup = "startup"

func scheduleStartupKey(taskKey string) string { return "schedule." + taskKey + ".run_at_startup" }

// ScheduleCadences answers a task's effective cron expressions: the stored override, or the default; none for a task
// that runs at startup only. A value stored before several were allowed is one bare expression.
func (s *Snapshot) ScheduleCadences(taskKey, defaultCadence string) []string {
	value, found := s.policy[scheduleCadenceKey(taskKey)]
	if !found || value == "" {
		return []string{defaultCadence}
	}
	if !strings.HasPrefix(value, "[") {
		return []string{value}
	}
	var cadences []string
	if err := json.Unmarshal([]byte(value), &cadences); err != nil || cadences == nil {
		return []string{defaultCadence}
	}
	return cadences
}

// ScheduleRunAtStartup answers whether a task fires once when Solarr starts; fallback is the
// task's own default.
func (s *Snapshot) ScheduleRunAtStartup(taskKey string, fallback bool) bool {
	return s.policyBool(scheduleStartupKey(taskKey), fallback)
}

// ScheduleEnabled answers whether a task should fire. Absent means true: a
// task nobody has touched runs on its default cadence.
func (s *Snapshot) ScheduleEnabled(taskKey string) bool {
	value, found := s.policy[scheduleEnabledKey(taskKey)]
	if !found {
		return true
	}
	return value != "false"
}

// SetScheduleCadences overrides one task's schedules (ADR-59, ADR-44: validated on write): cron expressions, the task
// firing at the earliest of them, and CadenceStartup.
func (c *Cache) SetScheduleCadences(ctx context.Context, cl clock.Clock, taskKey string, cadences []string) error {
	if problems := validateScheduleCadences(cadences, cl.Now()); len(problems) > 0 {
		return problems
	}
	values, err := scheduleValues(taskKey, cadences)
	if err != nil {
		return err
	}
	return c.setPolicies(ctx, cl, values)
}

// scheduleValues are the policy keys one list of schedules is stored as.
func scheduleValues(taskKey string, cadences []string) (map[string]string, error) {
	timed := []string{}
	startup := false
	for _, cadence := range cadences {
		if cadence == CadenceStartup {
			startup = true
			continue
		}
		timed = append(timed, cadence)
	}
	encoded, err := json.Marshal(timed)
	if err != nil {
		return nil, err
	}
	return map[string]string{scheduleCadenceKey(taskKey): string(encoded), scheduleStartupKey(taskKey): strconv.FormatBool(startup)}, nil
}

// SetScheduleEnabled enables or disables one task.
func (c *Cache) SetScheduleEnabled(ctx context.Context, cl clock.Clock, taskKey string, enabled bool) error {
	return c.setPolicy(ctx, cl, scheduleEnabledKey(taskKey), strconv.FormatBool(enabled))
}

func validateScheduleCadences(cadences []string, now time.Time) config.Problems {
	if len(cadences) == 0 || len(cadences) > maxScheduleCadences {
		return config.Problems{{Path: "cadences", Value: strconv.Itoa(len(cadences)),
			Expectation: fmt.Sprintf("between 1 and %d schedules", maxScheduleCadences)}}
	}
	var problems config.Problems
	seen := make(map[string]bool, len(cadences))
	for _, cadence := range cadences {
		if seen[cadence] {
			problems = append(problems, config.Problem{Path: "cadences", Value: cadence, Expectation: "each schedule once"})
			continue
		}
		seen[cadence] = true
		if cadence != CadenceStartup {
			problems = append(problems, validateScheduleCadence(cadence, now)...)
		}
	}
	return problems
}

func validateScheduleCadence(cadence string, now time.Time) config.Problems {
	parsed, err := scheduleCronParser.Parse(cadence)
	if err != nil {
		return config.Problems{{
			Path: "cadence", Value: cadence, Expectation: "a valid five-field cron expression",
		}}
	}
	if parsed.Next(now).IsZero() {
		return config.Problems{{
			Path: "cadence", Value: cadence,
			Expectation: "an expression that can actually fire, not one that parses but never matches (e.g. 30 February)",
		}}
	}
	return nil
}

// ScheduleEntry is one task's stored overrides in the settings export; a nil field was never changed.
type ScheduleEntry struct {
	Cadences     []string `yaml:"cadences,omitempty"`
	Enabled      *bool    `yaml:"enabled,omitempty"`
	RunAtStartup *bool    `yaml:"run_at_startup,omitempty"`
}

var scheduleTaskKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// scheduleOverrides collects every stored schedule.* policy by task; settings.db does not know
// the registered tasks, so it exports what was changed rather than every task.
func (s *Snapshot) scheduleOverrides() map[string]ScheduleEntry {
	overrides := make(map[string]ScheduleEntry)
	for key := range s.policy {
		rest, found := strings.CutPrefix(key, "schedule.")
		if !found {
			continue
		}
		taskKey, field, found := strings.Cut(rest, ".")
		if !found {
			continue
		}
		entry := overrides[taskKey]
		switch field {
		case "cadence":
			if s.policy[key] == "" {
				continue
			}
			entry.Cadences = s.ScheduleCadences(taskKey, "")
			if len(entry.Cadences) == 0 {
				// A list the export would drop as empty, which an import would read as never changed.
				entry.Cadences = []string{CadenceStartup}
			}
		case "enabled":
			enabled := s.ScheduleEnabled(taskKey)
			entry.Enabled = &enabled
		case "run_at_startup":
			run := s.ScheduleRunAtStartup(taskKey, false)
			entry.RunAtStartup = &run
		default:
			continue
		}
		overrides[taskKey] = entry
	}
	if len(overrides) == 0 {
		return nil
	}
	return overrides
}

// scheduleReference is a fixed instant to test "does this cadence ever fire" against, since a
// document is validated without a clock.
var scheduleReference = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

func validateScheduleEntries(entries map[string]ScheduleEntry) config.Problems {
	var problems config.Problems
	for taskKey, entry := range entries {
		path := "schedules." + taskKey
		if !scheduleTaskKeyPattern.MatchString(taskKey) {
			problems = append(problems, config.Problem{Path: path, Value: taskKey,
				Expectation: "a task key: lower case letters, digits and underscores"})
			continue
		}
		if entry.Cadences == nil {
			continue
		}
		for _, problem := range validateScheduleCadences(entry.Cadences, scheduleReference) {
			problem.Path = path + "." + problem.Path
			problems = append(problems, problem)
		}
	}
	return problems
}

// importSchedules writes each entry's overrides; a task the document leaves out keeps its own.
func importSchedules(ctx context.Context, queries *settingsdb.Queries, cl clock.Clock,
	entries map[string]ScheduleEntry,
) error {
	at := cl.Now().Unix()
	for taskKey, entry := range entries {
		values := make(map[string]string, 3)
		if entry.Cadences != nil {
			stored, err := scheduleValues(taskKey, entry.Cadences)
			if err != nil {
				return fmt.Errorf("schedules.%s: %w", taskKey, err)
			}
			values = stored
		}
		if entry.Enabled != nil {
			values[scheduleEnabledKey(taskKey)] = strconv.FormatBool(*entry.Enabled)
		}
		if entry.RunAtStartup != nil {
			values[scheduleStartupKey(taskKey)] = strconv.FormatBool(*entry.RunAtStartup)
		}
		for key, value := range values {
			err := queries.SetInstanceSetting(ctx, settingsdb.SetInstanceSettingParams{Key: key, ValueJson: value, UpdatedAt: at})
			if err != nil {
				return fmt.Errorf("schedules.%s: %w", taskKey, err)
			}
		}
	}
	return nil
}

// KeySearchingDecided marks that this instance has been through the first-start choice about automatic searching.
const KeySearchingDecided = "acquire.searching_decided"

// SearchingDecided says the first-start choice was made, so an upgrade or a restart does not make it again.
func (s *Snapshot) SearchingDecided() bool { return s.policyBool(KeySearchingDecided, false) }

// DecideSearching records the first-start choice; with off, the tasks that search and grab by themselves are
// disabled in the same write, to be switched on in the scheduler once a client and a monitoring choice exist.
func (c *Cache) DecideSearching(ctx context.Context, cl clock.Clock, off []string) error {
	values := map[string]string{KeySearchingDecided: "true"}
	for _, taskKey := range off {
		values[scheduleEnabledKey(taskKey)] = "false"
	}
	return c.setPolicies(ctx, cl, values)
}

// CarryScheduleOver gives a task that replaced another the schedule its predecessor was customised to, unless it has
// its own; the old keys stay behind, unread.
func (c *Cache) CarryScheduleOver(ctx context.Context, cl clock.Clock, from, to string) error {
	snapshot := c.Snapshot()
	values := map[string]string{}
	for _, pair := range [][2]string{
		{scheduleCadenceKey(from), scheduleCadenceKey(to)}, {scheduleEnabledKey(from), scheduleEnabledKey(to)},
		{scheduleStartupKey(from), scheduleStartupKey(to)},
	} {
		old, hadOld := snapshot.policy[pair[0]]
		if _, hasNew := snapshot.policy[pair[1]]; hadOld && !hasNew {
			values[pair[1]] = old
		}
	}
	if len(values) == 0 {
		return nil
	}
	return c.setPolicies(ctx, cl, values)
}
