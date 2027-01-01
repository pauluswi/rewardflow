package telemetry

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func TestStdoutTracingExportsSpansAndPropagatesTraceContext(t *testing.T) {
	var output bytes.Buffer
	provider, err := InstallStdoutTracing(&output)
	if err != nil {
		t.Fatal(err)
	}
	parentContext, parent := otel.Tracer("test").Start(context.Background(), "request")
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(parentContext, carrier)
	parentContextID := trace.SpanContextFromContext(parentContext).TraceID()
	parent.End()

	extracted := otel.GetTextMapPropagator().Extract(context.Background(), carrier)
	childContext, child := otel.Tracer("test").Start(extracted, "event.process")
	childContextID := trace.SpanContextFromContext(childContext).TraceID()
	child.End()

	shutdownContext, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := provider.Shutdown(shutdownContext); err != nil {
		t.Fatal(err)
	}
	if !parentContextID.IsValid() || parentContextID != childContextID {
		t.Fatalf("trace IDs parent=%s child=%s", parentContextID, childContextID)
	}
	if !strings.Contains(output.String(), "event.process") {
		t.Fatalf("stdout exporter omitted child span: %s", output.String())
	}
}
