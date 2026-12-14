package temporal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

func clearWorkerEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_EXECUTION_SIZE", "TEMPORAL_WORKER_ACTIVITIES_PER_SECOND", "TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_TASK_POLLERS", "TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_EXECUTION_SIZE", "TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_POLLERS", "TEMPORAL_WORKER_USE_VERSIONING", "TEMPORAL_WORKER_DEPLOYMENT_NAME", "TEMPORAL_WORKER_BUILD_ID", "TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND"} {
		t.Setenv(key, "")
	}
}

func TestWorkerOptionsLocalDefaults(t *testing.T) {
	clearWorkerEnv(t)
	options, err := WorkerOptionsFromEnv()
	require.NoError(t, err)
	require.Equal(t, worker.DeploymentOptions{}, options.DeploymentOptions)
	require.Equal(t, 1000, options.MaxConcurrentActivityExecutionSize)
	require.Equal(t, 1000, options.MaxConcurrentWorkflowTaskExecutionSize)
	require.Equal(t, 8*time.Second, options.WorkerStopTimeout)
	require.Equal(t, 100000.0, options.TaskQueueActivitiesPerSecond)
	require.True(t, options.DisableEagerActivities)
	require.NotEmpty(t, options.Identity)
}

func TestWorkerOptionsVersionedDeployment(t *testing.T) {
	clearWorkerEnv(t)
	t.Setenv("TEMPORAL_WORKER_USE_VERSIONING", "true")
	t.Setenv("TEMPORAL_WORKER_DEPLOYMENT_NAME", "onboarding")
	t.Setenv("TEMPORAL_WORKER_BUILD_ID", "pr23-build-1")
	t.Setenv("TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND", "2.5")
	options, err := WorkerOptionsFromEnv()
	require.NoError(t, err)
	require.True(t, options.DeploymentOptions.UseVersioning)
	require.Equal(t, worker.WorkerDeploymentVersion{DeploymentName: "onboarding", BuildID: "pr23-build-1"}, options.DeploymentOptions.Version)
	require.Equal(t, workflow.VersioningBehaviorPinned, options.DeploymentOptions.DefaultVersioningBehavior)
	require.Equal(t, 2.5, options.TaskQueueActivitiesPerSecond)
	require.True(t, options.DisableEagerActivities)
	require.Equal(t, 1000, options.MaxConcurrentActivityExecutionSize)
	require.Equal(t, 1000, options.MaxConcurrentWorkflowTaskExecutionSize)
	require.Equal(t, 8*time.Second, options.WorkerStopTimeout)
}

func TestWorkerOptionsRejectInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   map[string]string
		field string
	}{
		{"invalid boolean", map[string]string{"TEMPORAL_WORKER_USE_VERSIONING": "perhaps"}, "TEMPORAL_WORKER_USE_VERSIONING"},
		{"missing deployment", map[string]string{"TEMPORAL_WORKER_USE_VERSIONING": "true", "TEMPORAL_WORKER_BUILD_ID": "build-1"}, "TEMPORAL_WORKER_DEPLOYMENT_NAME"},
		{"missing build", map[string]string{"TEMPORAL_WORKER_USE_VERSIONING": "true", "TEMPORAL_WORKER_DEPLOYMENT_NAME": "onboarding"}, "TEMPORAL_WORKER_BUILD_ID"},
		{"blank deployment", map[string]string{"TEMPORAL_WORKER_USE_VERSIONING": "true", "TEMPORAL_WORKER_DEPLOYMENT_NAME": " \t", "TEMPORAL_WORKER_BUILD_ID": "build-1"}, "TEMPORAL_WORKER_DEPLOYMENT_NAME"},
		{"blank build", map[string]string{"TEMPORAL_WORKER_USE_VERSIONING": "true", "TEMPORAL_WORKER_DEPLOYMENT_NAME": "onboarding", "TEMPORAL_WORKER_BUILD_ID": " \t"}, "TEMPORAL_WORKER_BUILD_ID"},
		{"deployment without opt in", map[string]string{"TEMPORAL_WORKER_DEPLOYMENT_NAME": "onboarding"}, "TEMPORAL_WORKER_USE_VERSIONING"},
		{"build without opt in", map[string]string{"TEMPORAL_WORKER_BUILD_ID": "build-1"}, "TEMPORAL_WORKER_USE_VERSIONING"},
		{"disabled with version", map[string]string{"TEMPORAL_WORKER_USE_VERSIONING": "false", "TEMPORAL_WORKER_DEPLOYMENT_NAME": "onboarding", "TEMPORAL_WORKER_BUILD_ID": "build-1"}, "TEMPORAL_WORKER_USE_VERSIONING"},
		{"zero rate", map[string]string{"TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND": "0"}, "TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND"},
		{"negative rate", map[string]string{"TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND": "-1"}, "TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND"},
		{"invalid rate", map[string]string{"TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND": "invalid"}, "TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND"},
		{"nan rate", map[string]string{"TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND": "NaN"}, "TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND"},
		{"infinite rate", map[string]string{"TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND": "+Inf"}, "TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearWorkerEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			_, err := WorkerOptionsFromEnv()
			require.ErrorContains(t, err, tc.field)
		})
	}
}
