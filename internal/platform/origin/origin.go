// Package origin carries who a piece of work is being done for, a job or a user, so a record or a log line can name it.
package origin

import "context"

type key struct{}

// With names what the work under ctx is done for, as "job <type>" or "user <name>".
func With(ctx context.Context, who string) context.Context { return context.WithValue(ctx, key{}, who) }

// From answers that name, "" when nothing set one.
func From(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	who, _ := ctx.Value(key{}).(string)
	return who
}
