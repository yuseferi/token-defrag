// Package eval runs the paired benchmark: the same coding tasks with and
// without TokenDefrag, comparing billed cost and whether each task still
// passes its check.
package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"gopkg.in/yaml.v3"
)

// Task is one benchmark task, loaded from <dir>/task.yaml.
type Task struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Prompts     []string `yaml:"prompts"`
	// Setup runs in the fresh copy before the agent starts, for example to
	// generate large files that would bloat the repository.
	Setup string `yaml:"setup"`
	// Check runs after the agent finishes; exit status 0 means the task passed.
	Check    string `yaml:"check"`
	MaxTurns int    `yaml:"max_turns"`
	// Mock scripts the offline model: per prompt, the shell commands it runs
	// and the reply it ends with. $TASK_DIR points at the task directory.
	Mock []MockTurn `yaml:"mock"`

	Dir string `yaml:"-"`
}

// MockTurn is the scripted model behaviour for one prompt.
type MockTurn struct {
	Bash  []string `yaml:"bash"`
	Reply string   `yaml:"reply"`
}

// validName keeps task names to one safe path component; they become
// directory names under the output root.
var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// LoadTasks reads every task under root, sorted by name.
func LoadTasks(root string, only []string) ([]Task, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read tasks: %w", err)
	}
	wanted := map[string]bool{}
	for _, name := range only {
		wanted[name] = true
	}
	var tasks []Task
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir, err := filepath.Abs(filepath.Join(root, entry.Name()))
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(dir, "task.yaml"))
		if err != nil {
			continue
		}
		var task Task
		if err := yaml.Unmarshal(data, &task); err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if task.Name == "" {
			task.Name = entry.Name()
		}
		if !validName.MatchString(task.Name) {
			return nil, fmt.Errorf("%s: task names may use only letters, digits, '.', '_' and '-'", entry.Name())
		}
		if len(wanted) > 0 && !wanted[task.Name] {
			continue
		}
		if len(task.Prompts) == 0 || task.Check == "" {
			return nil, fmt.Errorf("%s: a task needs prompts and a check", task.Name)
		}
		if task.MaxTurns <= 0 {
			task.MaxTurns = 30
		}
		task.Dir = dir
		tasks = append(tasks, task)
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Name < tasks[j].Name })
	if len(tasks) == 0 {
		return nil, fmt.Errorf("no tasks found under %s", root)
	}
	return tasks, nil
}
