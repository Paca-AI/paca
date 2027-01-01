package hooks

import "context"

type resultSinkContextKey struct{}

// WithResultSink attaches a per-turn hook observer to ctx.
func WithResultSink(ctx context.Context, sink ResultSink) context.Context {
	return context.WithValue(ctx, resultSinkContextKey{}, sink)
}

// ResultSinkFromContext returns the per-turn hook observer, if configured.
func ResultSinkFromContext(ctx context.Context) ResultSink {
	sink, _ := ctx.Value(resultSinkContextKey{}).(ResultSink)
	return sink
}
