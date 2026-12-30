package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/kehrwasser/bluegreen/internal/compose"
	"github.com/kehrwasser/bluegreen/internal/delegate"
	"github.com/kehrwasser/bluegreen/internal/recovery"
	"github.com/spf13/cobra"
)

func newInitCommand() *cobra.Command {
	var composeFile string
	var seedFile string
	var portOffset int
	command := &cobra.Command{
		Use:   "init",
		Short: "Initialize a Compose project and its delegate without updating existing services",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			ctx := command.Context()
			currentFile, seed, err := initializationFiles(composeFile, seedFile)
			if err != nil {
				return err
			}
			projectFile := currentFile
			if seed != "" {
				projectFile = seed
			}
			project, err := compose.DiscoverProject(ctx, projectFile)
			if err != nil {
				return err
			}
			directory, err := stateDirectory()
			if err != nil {
				return err
			}
			session, err := recovery.Open(directory, project.Name)
			if err != nil {
				return err
			}
			defer session.Close()
			pending, err := session.HasPending()
			if err != nil {
				return err
			}
			if pending {
				return fmt.Errorf("unfinished deployment: resume or roll back before initialization")
			}
			runner := delegate.DockerRunner{}
			exists, err := projectExists(ctx, runner, project.Name)
			if err != nil {
				return err
			}
			delegates, err := delegate.List(ctx, runner, project.Name)
			if err != nil {
				return err
			}
			if seed != "" && (exists || len(delegates) != 0) {
				return fmt.Errorf("cannot seed: Compose project or delegate already exists for %q", project.Name)
			}
			if len(delegates) != 0 {
				if !exists {
					return fmt.Errorf("delegate exists without Compose project %q", project.Name)
				}
				if _, err := delegate.FindProjectDelegate(ctx, runner, project.Name); err != nil {
					return err
				}
				fmt.Fprintln(command.OutOrStdout(), "Already initialized")
				return nil
			}
			if !exists {
				if _, err := delegate.InitialProject(project, portOffset); err != nil {
					return err
				}
				if seed != "" {
					if err := publishSeed(seed, currentFile); err != nil {
						return err
					}
					project, err = compose.LoadProject(ctx, currentFile)
					if err != nil {
						return err
					}
				}
				args := []string{"compose", "--project-name", project.Name}
				for _, path := range project.ComposeFiles {
					args = append(args, "--file", path)
				}
				args = append(args, "up", "-d", "--wait")
				if err := runner.Run(ctx, nil, args...); err != nil {
					return err
				}
			}
			proxy, err := delegate.DiscoverProject(ctx, runner, project.WorkingDir, project.Name, portOffset)
			if err != nil {
				return err
			}
			if err := proxy.Start(ctx, runner); err != nil {
				return err
			}
			fmt.Fprintf(command.OutOrStdout(), "Initialized %s\n", project.Name)
			for _, route := range proxy.Routes {
				fmt.Fprintf(command.OutOrStdout(), "Delegate: http://127.0.0.1:%d -> %s:%d\n", route.ListenerPort, route.Service, route.UpstreamPort)
			}
			return nil
		},
	}
	command.Flags().StringVarP(&composeFile, "file", "f", "", "Compose file (default: automatic discovery)")
	command.Flags().StringVar(&seedFile, "seed", "", "Initial Compose file used only when no current file or project exists")
	command.Flags().IntVar(&portOffset, "port-offset", 10000, "Delegate listener offset")
	return command
}

func initializationFiles(currentFile, seedFile string) (string, string, error) {
	if seedFile == "" {
		return currentFile, "", nil
	}
	if currentFile == "" {
		files, err := compose.DiscoverFiles()
		if err != nil {
			return "", "", err
		}
		if len(files) != 0 {
			return "", "", nil
		}
		currentFile = "compose.yml"
	}
	missing, err := currentMissing(currentFile)
	if err != nil || !missing {
		return currentFile, "", err
	}
	currentFile, err = filepath.Abs(currentFile)
	if err != nil {
		return "", "", err
	}
	seedFile, err = filepath.Abs(seedFile)
	if err != nil {
		return "", "", err
	}
	if filepath.Dir(currentFile) != filepath.Dir(seedFile) {
		return "", "", fmt.Errorf("seed and current Compose files must be in the same directory")
	}
	return currentFile, seedFile, nil
}

// Publish the initial configuration before starting Docker so a failed startup
// can be retried without losing the configuration used to create containers.
func publishSeed(seedFile, currentFile string) error {
	content, err := os.ReadFile(seedFile)
	if err != nil {
		return err
	}
	staged, err := os.CreateTemp(filepath.Dir(currentFile), ".bluegreen-seed-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	_, writeErr := staged.Write(content)
	closeErr := staged.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(staged.Name(), currentFile)
}
