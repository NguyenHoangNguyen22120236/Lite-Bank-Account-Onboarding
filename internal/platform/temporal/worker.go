package temporal

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// WorkerOptionsFromEnv validates worker settings before any connection is opened.
// All pollers sharing a task queue must use the same queue dispatch rate.
func WorkerOptionsFromEnv() (worker.Options, error) {
	versioning, versionErr := strconv.ParseBool(setting("TEMPORAL_WORKER_USE_VERSIONING", "false"))
	name, build := os.Getenv("TEMPORAL_WORKER_DEPLOYMENT_NAME"), os.Getenv("TEMPORAL_WORKER_BUILD_ID")
	maxConcurrentActivityExecutionSize, activitySizeErr := strconv.Atoi(setting("TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_EXECUTION_SIZE", "1000"))
	workerActivitiesPerSecond, workerRateErr := strconv.ParseFloat(setting("TEMPORAL_WORKER_ACTIVITIES_PER_SECOND", "100000"), 64)
	taskQueueActivitiesPerSecond, queueRateErr := strconv.ParseFloat(setting("TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND", "100000"), 64)
	maxConcurrentActivityTaskPollers, activityPollersErr := strconv.Atoi(setting("TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_TASK_POLLERS", "2"))
	maxConcurrentWorkflowTaskExecutionSize, workflowSizeErr := strconv.Atoi(setting("TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_EXECUTION_SIZE", "1000"))
	maxConcurrentWorkflowTaskPollers, workflowPollersErr := strconv.Atoi(setting("TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_POLLERS", "2"))

	switch {
	case versionErr != nil:
		return worker.Options{}, errors.New("TEMPORAL_WORKER_USE_VERSIONING must be a boolean")
	case !versioning && (name != "" || build != ""):
		return worker.Options{}, errors.New("TEMPORAL_WORKER_USE_VERSIONING must be true when deployment identifiers are set")
	case versioning && (name == "" || strings.TrimSpace(name) != name):
		return worker.Options{}, errors.New("TEMPORAL_WORKER_DEPLOYMENT_NAME must be nonblank without surrounding whitespace")
	case versioning && (build == "" || strings.TrimSpace(build) != build):
		return worker.Options{}, errors.New("TEMPORAL_WORKER_BUILD_ID must be nonblank without surrounding whitespace")
	case activitySizeErr != nil || maxConcurrentActivityExecutionSize < 1:
		return worker.Options{}, errors.New("TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_EXECUTION_SIZE must be a positive integer")
	case workerRateErr != nil || workerActivitiesPerSecond <= 0 || math.IsNaN(workerActivitiesPerSecond) || math.IsInf(workerActivitiesPerSecond, 0):
		return worker.Options{}, errors.New("TEMPORAL_WORKER_ACTIVITIES_PER_SECOND must be a finite positive number")
	case queueRateErr != nil || taskQueueActivitiesPerSecond <= 0 || math.IsNaN(taskQueueActivitiesPerSecond) || math.IsInf(taskQueueActivitiesPerSecond, 0):
		return worker.Options{}, errors.New("TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND must be a finite positive number")
	case activityPollersErr != nil || maxConcurrentActivityTaskPollers < 1:
		return worker.Options{}, errors.New("TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_TASK_POLLERS must be a positive integer")
	case workflowSizeErr != nil || maxConcurrentWorkflowTaskExecutionSize < 2:
		return worker.Options{}, errors.New("TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_EXECUTION_SIZE must be an integer >= 2")
	case workflowPollersErr != nil || maxConcurrentWorkflowTaskPollers < 2:
		return worker.Options{}, errors.New("TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_POLLERS must be an integer >= 2")
	}
	options := worker.Options{
		Identity:               "onboarding-" + uuid.NewString(),
		WorkerStopTimeout:      8 * time.Second,
		DisableEagerActivities: true,

		// Worker
		MaxConcurrentActivityExecutionSize: maxConcurrentActivityExecutionSize,
		WorkerActivitiesPerSecond:          workerActivitiesPerSecond,
		TaskQueueActivitiesPerSecond:       taskQueueActivitiesPerSecond,
		MaxConcurrentActivityTaskPollers:   maxConcurrentActivityTaskPollers,

		// Workflow
		MaxConcurrentWorkflowTaskExecutionSize: maxConcurrentWorkflowTaskExecutionSize,
		MaxConcurrentWorkflowTaskPollers:       maxConcurrentWorkflowTaskPollers,
	}
	if versioning {
		options.DeploymentOptions = worker.DeploymentOptions{
			UseVersioning:             true,
			Version:                   worker.WorkerDeploymentVersion{DeploymentName: name, BuildID: build},
			DefaultVersioningBehavior: workflow.VersioningBehaviorPinned,
		}
	}
	return options, nil
}
