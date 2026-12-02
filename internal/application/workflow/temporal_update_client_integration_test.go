package workflow

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/config"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	temporalworkflow "go.temporal.io/sdk/workflow"
)

// This fixture isolates actual SDK/server semantics that the in-memory suite
// does not establish: Update ID deduplication, caller timeout, retained results,
// and accepted-handler replay on another worker. Business persistence is covered
// independently; this fixture does not pretend to commit a database review.
func reviewUpdateServerFixture(ctx temporalworkflow.Context) error {
	finishing := false
	err := temporalworkflow.SetUpdateHandler(ctx, "ReviewApplication", func(ctx temporalworkflow.Context, command domain.ReviewCommand) (domain.ReviewCommand, error) {
		finishing = true
		if err := temporalworkflow.Sleep(ctx, 2*time.Second); err != nil {
			return domain.ReviewCommand{}, err
		}
		return command, nil
	})
	if err != nil {
		return err
	}
	return temporalworkflow.Await(ctx, func() bool { return finishing && temporalworkflow.AllHandlersFinished(ctx) })
}

func TestIntegrationReviewUpdateDeduplicationTimeoutRestartAndClosure(t *testing.T) {
	require.NoError(t, config.LoadDotEnv("../../../.env"))
	address := os.Getenv("TEST_TEMPORAL_ADDRESS")
	if address == "" {
		t.Skip("TEST_TEMPORAL_ADDRESS is not set")
	}
	namespace := os.Getenv("TEST_TEMPORAL_NAMESPACE")
	if namespace == "" {
		namespace = "default"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := client.DialContext(ctx, client.Options{HostPort: address, Namespace: namespace})
	require.True(t, err == nil, "cannot connect to disposable Temporal server (details omitted)")
	t.Cleanup(c.Close)
	id, queue := uuid.NewString(), "review-update-test-"+uuid.NewString()
	newWorker := func() worker.Worker {
		w := worker.New(c, queue, worker.Options{})
		w.RegisterWorkflow(reviewUpdateServerFixture)
		return w
	}
	firstWorker := newWorker()
	require.NoError(t, firstWorker.Start())
	firstStopped := false
	t.Cleanup(func() {
		if !firstStopped {
			firstWorker.Stop()
		}
	})
	run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: queue}, reviewUpdateServerFixture)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cleanupCancel()
		// This UUID belongs exclusively to this disposable integration test.
		_ = c.TerminateWorkflow(cleanupCtx, id, run.GetRunID(), "review Update test cleanup")
	})
	command := domain.ReviewCommand{ApplicationID: uuid.MustParse(id), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved, Reason: new("")}
	options := client.UpdateWorkflowOptions{WorkflowID: id, RunID: run.GetRunID(), UpdateID: command.ReviewRequestID.String(), UpdateName: "ReviewApplication", Args: []any{command}, WaitForStage: client.WorkflowUpdateStageAccepted}
	handle, err := c.UpdateWorkflow(ctx, options)
	require.NoError(t, err)
	shortCtx, shortCancel := context.WithTimeout(ctx, time.Millisecond)
	var result domain.ReviewCommand
	err = handle.Get(shortCtx, &result)
	shortCancel()
	require.Error(t, err, "accepted Update must still be executing")

	// Stop before the durable timer fires, then replay the accepted handler on
	// another worker using the same registered Workflow and task queue.
	firstWorker.Stop()
	firstStopped = true
	secondWorker := newWorker()
	require.NoError(t, secondWorker.Start())
	t.Cleanup(secondWorker.Stop)
	changed := command
	changed.Decision, changed.Reason = domain.HumanReviewRejected, nil
	options.Args = []any{changed}
	duplicate, err := c.UpdateWorkflow(ctx, options)
	require.NoError(t, err)
	require.NoError(t, duplicate.Get(ctx, &result))
	require.Equal(t, command, result, "Temporal can return the original result for a changed payload; Main BE must compare durable payloads")
	require.NoError(t, run.Get(ctx, nil), "Workflow closure must wait for its accepted Update handler")
	retained := c.GetWorkflowUpdateHandle(client.GetWorkflowUpdateHandleOptions{WorkflowID: id, RunID: run.GetRunID(), UpdateID: command.ReviewRequestID.String()})
	require.NoError(t, retained.Get(ctx, &result))
	require.Equal(t, command, result, "retained result survives successful closure")
}
