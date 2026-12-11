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
	rate, rateErr := strconv.ParseFloat(setting("TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND", "10"), 64)

	switch {
	case versionErr != nil:
		return worker.Options{}, errors.New("TEMPORAL_WORKER_USE_VERSIONING must be a boolean")
	case !versioning && (name != "" || build != ""):
		return worker.Options{}, errors.New("TEMPORAL_WORKER_USE_VERSIONING must be true when deployment identifiers are set")
	case versioning && (name == "" || strings.TrimSpace(name) != name):
		return worker.Options{}, errors.New("TEMPORAL_WORKER_DEPLOYMENT_NAME must be nonblank without surrounding whitespace")
	case versioning && (build == "" || strings.TrimSpace(build) != build):
		return worker.Options{}, errors.New("TEMPORAL_WORKER_BUILD_ID must be nonblank without surrounding whitespace")
	case rateErr != nil || rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0):
		return worker.Options{}, errors.New("TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND must be a finite positive number")
	}
	options := worker.Options{
		Identity:                               "onboarding-" + uuid.NewString(),
		MaxConcurrentActivityExecutionSize:     30,
		// MaxConcurrentActivityTaskPollers: ,
		MaxConcurrentWorkflowTaskExecutionSize: 20,
		WorkerStopTimeout:                      8 * time.Second,
		TaskQueueActivitiesPerSecond:           rate,
		DisableEagerActivities:                 true,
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
