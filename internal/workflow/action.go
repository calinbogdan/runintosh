package workflow

import (
	"fmt"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"
)

// maxDepth is how far composite actions may nest, as on GitHub.
const maxDepth = 10

// DockerCheck returns a UsesDocker that reads each action's definition. read
// fetches a file from a repository; repo and ref are where the workflow lives.
func DockerCheck(repo, ref string, read func(repo, path, ref string) (string, error)) UsesDocker {
	type answer struct {
		docker bool
		err    error
	}
	known := map[string]answer{}
	var check func(action, repo, ref string, depth int) (bool, error)
	check = func(action, repo, ref string, depth int) (bool, error) {
		if strings.HasPrefix(action, "docker://") {
			return true, nil
		}
		if depth > maxDepth {
			return false, fmt.Errorf("%s nests too deeply", action)
		}
		dir := ""
		if local, ok := strings.CutPrefix(action, "./"); ok {
			dir = local
		} else {
			name, version, ok := strings.Cut(action, "@")
			parts := strings.SplitN(name, "/", 3)
			if !ok || len(parts) < 2 {
				return false, fmt.Errorf("%s isn't a valid action", action)
			}
			repo, ref = parts[0]+"/"+parts[1], version
			if len(parts) == 3 {
				dir = parts[2]
			}
		}
		key := repo + "@" + ref + "/" + dir
		if a, ok := known[key]; ok {
			return a.docker, a.err
		}
		docker, err := func() (bool, error) {
			text, err := read(repo, path.Join(dir, "action.yml"), ref)
			if err != nil {
				if text, err = read(repo, path.Join(dir, "action.yaml"), ref); err != nil {
					return false, err
				}
			}
			var def struct {
				Runs struct {
					Using string
					Steps []struct{ Uses string }
				}
			}
			if err := yaml.Unmarshal([]byte(text), &def); err != nil {
				return false, err
			}
			if strings.EqualFold(def.Runs.Using, "docker") {
				return true, nil
			}
			var unknown error
			for _, s := range def.Runs.Steps {
				// "./" in a composite action means the workflow's repository.
				if s.Uses == "" || strings.HasPrefix(s.Uses, "./") {
					continue
				}
				docker, err := check(s.Uses, repo, ref, depth+1)
				if docker {
					return true, nil
				}
				if err != nil {
					unknown = err
				}
			}
			return false, unknown
		}()
		known[key] = answer{docker, err}
		return docker, err
	}
	return func(action string) (bool, error) { return check(action, repo, ref, 0) }
}
