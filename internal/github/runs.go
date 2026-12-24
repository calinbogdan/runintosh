package github

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// PastJob is a job that succeeded on one of GitHub's own runners.
type PastJob struct {
	Name  string // with any matrix values
	Label string // what its runs-on asked for
	Took  time.Duration
}

// PastJobs lists the jobs of a workflow file's newest successful runs, leaving
// out self-hosted runners. A zero before means up to now.
func PastJobs(api API, repo, workflow string, before time.Time) ([]PastJob, error) {
	const runs = 20
	path := fmt.Sprintf("repos/%s/actions/workflows/%s/runs?status=success&per_page=%d", repo, url.PathEscape(workflow), runs)
	if !before.IsZero() {
		path += "&created=" + url.QueryEscape("<"+before.UTC().Format(time.RFC3339))
	}
	var list struct {
		Runs []struct{ ID int64 } `json:"workflow_runs"`
	}
	if err := api.API("GET", path, nil, &list); err != nil {
		if IsStatus(err, http.StatusNotFound) {
			return nil, nil // renamed or deleted since
		}
		return nil, err
	}
	var out []PastJob
	for _, run := range list.Runs {
		var got struct {
			Jobs []struct {
				Name, Conclusion string
				Labels           []string
				Started          time.Time `json:"started_at"`
				Completed        time.Time `json:"completed_at"`
			}
		}
		if err := api.API("GET", fmt.Sprintf("repos/%s/actions/runs/%d/jobs?per_page=100", repo, run.ID), nil, &got); err != nil {
			return nil, err
		}
		for _, j := range got.Jobs {
			selfHosted := slices.ContainsFunc(j.Labels, func(l string) bool { return strings.EqualFold(l, "self-hosted") })
			if j.Conclusion != "success" || len(j.Labels) != 1 || selfHosted {
				continue
			}
			out = append(out, PastJob{Name: j.Name, Label: j.Labels[0], Took: j.Completed.Sub(j.Started)})
		}
	}
	return out, nil
}
