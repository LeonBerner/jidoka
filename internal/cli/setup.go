package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/runner"
)

type setupFile struct {
	Path    string         `json:"path"`
	Origin  factory.Origin `json:"origin"`
	Change  factory.Change `json:"change,omitempty"`
	Content *string        `json:"content,omitempty"`
	Diff    string         `json:"diff,omitempty"`
}

type setupFiles struct {
	Folder   string      `json:"folder"`
	Problems []string    `json:"problems"`
	Files    []setupFile `json:"files"`
}

type setupWarning struct {
	Path   string         `json:"path"`
	Reason factory.Change `json:"reason"`
}

type setupProblems struct {
	Folder   string         `json:"folder"`
	Problems []string       `json:"problems"`
	Warnings []setupWarning `json:"warnings"`
}

func newSetupCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{
		Use:   "setup",
		Short: "Show, compare, check and copy the factory files in effect",
		Long: "Tsune has built-in factory files, and a file in your factory folder replaces the built-in one with the\n" +
			"same path. These commands read the folder on this machine. They need no server and no database.\n\n" +
			"The exit code is 1 when the factory does not load against config.yaml, and when eject cannot read or\n" +
			"write the folder. It is 2 for a wrong name, for a refused copy, for a folder or a config.yaml that you\n" +
			"named and that does not exist, and for a config.yaml that is not valid.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error { return command.Help() },
	}
	root.AddCommand(newSetupShowCommand(options), newSetupDiffCommand(options), newSetupCheckCommand(options), newSetupEjectCommand(options))
	return root
}

func newSetupShowCommand(options *commandOptions) *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "show [FILE]",
		Short: "List the files in effect and where each comes from, or print one",
		Long: "List each factory file in effect. A file comes from the program, or from your folder as a changed, a new\n" +
			"or an equal file. With FILE, print that file.\n\n" +
			"Two things can change what one job gets. A file in projects/ changes the shared prompts and skills for one\n" +
			"project. And the merge gate uses .tsune/merge-policy.md on the default branch of the repository, if there is\n" +
			"one, in place of prompts/merge-policy.md.\n\n" +
			"If the factory does not load, no file is in effect. The command then prints each problem that tsune setup\n" +
			"check finds, still prints the files, and exits with 1.\n\n" +
			"Only a terminal gets control characters as text, such as \\x1b. A file or a pipe gets the exact bytes.",
		Example: "  tsune setup show\n  tsune setup show agents/implement.md",
		Args:    cobra.MaximumNArgs(1),
	}
	addSetupFolderFlag(command)
	command.Flags().BoolVar(&asJSON, "json", false, "print the answer as JSON")
	command.RunE = func(command *cobra.Command, args []string) error {
		read, paths, err := openSetup(command, options, args)
		if err != nil {
			return err
		}
		layers, answer := read.layers, setupFiles{Folder: read.folder, Problems: read.problems, Files: []setupFile{}}
		for _, path := range paths {
			file := setupFile{Path: path, Origin: layers.Origins[path], Change: layers.Change(path)}
			if len(args) == 1 {
				content := layers.Sources[path]
				file.Content = &content
			}
			answer.Files = append(answer.Files, file)
		}
		switch {
		case asJSON:
			err = printJSON(options.stdout, answer)
		case len(answer.Files) == 0:
		case len(args) == 1:
			err = printText(options.stdout, *answer.Files[0].Content)
		default:
			err = printText(options.stdout, setupListing(answer.Files, read))
		}
		return errors.Join(err, read.notInEffect())
	}
	return command
}

func setupListing(files []setupFile, read setupRead) string {
	var text strings.Builder
	for _, file := range files {
		origin := string(file.Origin)
		if file.Change != "" {
			origin += " (" + string(file.Change) + ")"
		}
		fmt.Fprintf(&text, "%-16s  %s\n", origin, file.Path)
	}
	where := "The folder is " + read.folder
	if !read.layers.Folder.Exists {
		where = "The folder " + read.folder + " does not exist"
	}
	count := "%d files in effect"
	if !read.loads() {
		count = "%d files, and none is in effect until you fix the problem"
	}
	fmt.Fprintf(&text, "\n"+count+". %s.\n", len(files), where)
	return text.String()
}

func newSetupDiffCommand(options *commandOptions) *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "diff [FILE]",
		Short: "Show how your files differ from the built-in ones",
		Long: "Print a unified diff for each file of your folder that replaces a built-in one. Then list your new files,\n" +
			"your project overlays, and the copies that are equal to the built-in file. An equal copy gets no\n" +
			"updates, so delete it if you do not need it. The exit code is 0 also when files differ.\n\n" +
			"If the factory does not load, no file is in effect. The command then prints each problem that tsune setup\n" +
			"check finds, still prints the diffs, and exits with 1.\n\n" +
			"Only a terminal gets control characters as text, such as \\x1b. A file or a pipe gets the exact bytes.",
		Example: "  tsune setup diff\n  tsune setup diff agents/implement.md",
		Args:    cobra.MaximumNArgs(1),
	}
	addSetupFolderFlag(command)
	command.Flags().BoolVar(&asJSON, "json", false, "print the answer as JSON")
	command.RunE = func(command *cobra.Command, args []string) error {
		read, paths, err := openSetup(command, options, args)
		if err != nil {
			return err
		}
		layers, answer := read.layers, setupFiles{Folder: read.folder, Problems: read.problems, Files: []setupFile{}}
		for _, path := range paths {
			if change := layers.Change(path); change != "" || len(args) == 1 {
				answer.Files = append(answer.Files, setupFile{Path: path, Origin: layers.Origins[path], Change: change, Diff: layers.Diff(path)})
			}
		}
		switch {
		case asJSON:
			err = printJSON(options.stdout, answer)
		case len(paths) == 0:
		case len(args) == 1:
			err = printText(options.stdout, setupDiffOf(answer.Files[0]))
		default:
			err = printText(options.stdout, setupDiff(answer.Files, read.loads()))
		}
		return errors.Join(err, read.notInEffect())
	}
	return command
}

func setupDiffOf(file setupFile) string {
	switch {
	case file.Origin == factory.OriginProgram:
		return file.Path + " comes from the program.\n"
	case factory.IsOverlay(file.Path):
		return file.Path + " is a project overlay, which changes the shared files for one project.\n"
	case file.Change == factory.ChangeNew:
		return file.Path + " is a new file, with no built-in file.\n"
	case file.Change == factory.ChangeEqual:
		return file.Path + " is equal to the built-in file. Delete it to get updates.\n"
	}
	return file.Diff
}

func setupDiff(files []setupFile, loads bool) string {
	var diffs, added, overlays, equal strings.Builder
	for _, file := range files {
		diffs.WriteString(file.Diff)
		list := &added
		switch {
		case file.Change == factory.ChangeChanged:
			continue
		case file.Change == factory.ChangeEqual:
			list = &equal
		case factory.IsOverlay(file.Path):
			list = &overlays
		}
		list.WriteString("  " + file.Path + "\n")
	}
	var parts []string
	if diffs.Len() > 0 {
		parts = append(parts, diffs.String())
	}
	for _, list := range []struct{ heading, paths string }{
		{"New files, with no built-in file:", added.String()},
		{"Project overlays, which change the shared files for one project:", overlays.String()},
		{"Equal to the built-in files. Delete these copies to get updates:", equal.String()},
	} {
		if list.paths != "" {
			parts = append(parts, list.heading+"\n"+list.paths)
		}
	}
	if len(parts) == 0 && loads {
		return "Each file in effect comes from the program.\n"
	}
	return strings.Join(parts, "\n")
}

func newSetupCheckCommand(options *commandOptions) *cobra.Command {
	var asJSON bool
	command := &cobra.Command{
		Use:   "check",
		Short: "Check that the factory loads against config.yaml, with no server and no database",
		Long: "Load config.yaml and the factory as tsune start does: the built-in files of this program, with those of\n" +
			"your folder over them. Print every problem, or what the folder replaces and adds. Warn about each copy\n" +
			"that is equal to the built-in file, because it gets no updates.\n\n" +
			"Run it before a restart or a reload, and in CI. A control plane that runs another version of Tsune has\n" +
			"its own built-in files.",
		Args: cobra.NoArgs,
	}
	addSetupFolderFlag(command)
	command.Flags().BoolVar(&asJSON, "json", false, "print the answer as JSON")
	command.RunE = func(command *cobra.Command, _ []string) error {
		tsuneConfig, err := loadConfig(options)
		if err != nil {
			return err
		}
		read, err := readSetup(setupFolder(command, tsuneConfig), &tsuneConfig)
		if err != nil {
			return err
		}
		return printSetupCheck(options, read, asJSON)
	}
	return command
}

func printSetupCheck(options *commandOptions, read setupRead, asJSON bool) error {
	answer := setupProblems{Folder: read.folder, Problems: read.problems, Warnings: []setupWarning{}}
	for _, path := range read.layers.Folder.Replaces {
		if read.layers.Change(path) == factory.ChangeEqual {
			answer.Warnings = append(answer.Warnings, setupWarning{Path: path, Reason: factory.ChangeEqual})
		}
	}
	if asJSON {
		if err := printJSON(options.stdout, answer); err != nil {
			return err
		}
	} else if len(answer.Warnings) > 0 {
		fmt.Fprintln(options.stderr, "tsune: warning: these files equal the built-in ones. Delete them to get updates:")
		for _, warning := range answer.Warnings {
			fmt.Fprintln(options.stderr, "  "+warning.Path)
		}
	}
	if !read.loads() {
		return &runner.RuntimeError{Cause: errors.New(read.problemText())}
	}
	if asJSON {
		return nil
	}
	fmt.Fprintf(options.stdout, "factory loads: %s, %s, %s\n", evalCount(len(read.loaded.Pipelines), "pipeline", "pipelines"),
		evalCount(len(read.loaded.Agents), "agent", "agents"), evalCount(len(read.loaded.Automations), "automation", "automations"))
	fmt.Fprintln(options.stdout, visibleControls(read.loaded.Folder.Summary()))
	return nil
}

func newSetupEjectCommand(options *commandOptions) *cobra.Command {
	command := &cobra.Command{
		Use:   "eject FILE",
		Short: "Copy a built-in file into your folder, so that you can change it",
		Long: "Copy one built-in file into your folder. The copy replaces the built-in file and gets no updates from\n" +
			"Tsune. The command never replaces a file, and it never writes through a link in the folder.",
		Example: "  tsune setup eject prompts/merge-policy.md",
		Args:    cobra.ExactArgs(1),
	}
	addSetupFolderFlag(command)
	command.RunE = func(command *cobra.Command, args []string) error {
		folder, _, err := setupSource(command, options)
		if err != nil {
			return err
		}
		created, err := factory.Eject(factory.Shipped(), folder, args[0])
		if errors.Is(err, fs.ErrNotExist) && folder.NamedBy == "" {
			if home := filepath.Dir(folder.Path); isAbsent(home) {
				err = noFolder(home)
			}
		}
		if err != nil {
			problem := errors.New(visibleControls(err.Error() + ejectRemedy(err, args[0], setupFlags(command, options))))
			if _, disk := errors.AsType[*fs.PathError](err); disk {
				return &runner.RuntimeError{Cause: problem}
			}
			return problem
		}
		return printText(options.stdout, "created "+created+"\nIt replaces the built-in file, and gets no updates from Tsune.\n")
	}
	return command
}

func ejectRemedy(err error, name, flags string) string {
	switch {
	case errors.Is(err, factory.ErrNotBuiltIn):
		return ". Run tsune setup show" + flags + " to list the files"
	case errors.Is(err, factory.ErrAlreadyThere):
		return ". Run tsune setup diff " + name + flags + " to compare it with the built-in file"
	}
	return ""
}

const setupFolderFlag = "dir"

func addSetupFolderFlag(command *cobra.Command) {
	command.Flags().String(setupFolderFlag, "", "use this factory folder instead of the one that config.yaml gives")
}

// setupFlags are the flags of the call that a command in a hint needs too.
func setupFlags(command *cobra.Command, options *commandOptions) string {
	flags := configFlag(options.configPath)
	if flag := command.Flags().Lookup(setupFolderFlag); flag.Changed {
		flags = " --" + setupFolderFlag + " " + shellWord(flag.Value.String()) + flags
	}
	return flags
}

// setupSource has no configuration when --dir names the folder and the person
// has no config.yaml.
func setupSource(command *cobra.Command, options *commandOptions) (factory.Folder, *config.Config, error) {
	tsuneConfig, err := loadConfig(options)
	folder := setupFolder(command, tsuneConfig)
	if err == nil && command.Flags().Changed(setupFolderFlag) {
		if isAbsent(tsuneConfig.Path()) {
			return folder, nil, nil
		}
	}
	return folder, &tsuneConfig, err
}

func isAbsent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func setupFolder(command *cobra.Command, tsuneConfig config.Config) factory.Folder {
	if flag := command.Flags().Lookup(setupFolderFlag); flag.Changed {
		return factory.Folder{Path: flag.Value.String(), NamedBy: "--" + setupFolderFlag}
	}
	return tsuneConfig.Server.FactoryFolder()
}

type setupRead struct {
	folder   string
	layers   factory.Layers
	loaded   *factory.Factory
	problems []string
}

func (r setupRead) loads() bool { return len(r.problems) == 0 }

func (r setupRead) problemText() string {
	var text strings.Builder
	text.WriteString("the factory does not load:")
	for _, problem := range r.problems {
		// The text of a file can put a newline in a problem, and so forge the next one.
		text.WriteString("\n" + strings.ReplaceAll(problem, "\n", "\n  "))
	}
	return text.String()
}

func (r setupRead) notInEffect() error {
	if r.loads() {
		return nil
	}
	return &runner.RuntimeError{Cause: errors.New("the files are not in effect until you fix this")}
}

func readSetup(folder factory.Folder, tsuneConfig *config.Config) (setupRead, error) {
	layers, readProblem := factory.ReadLayers(factory.Shipped(), folder)
	if errors.Is(readProblem, factory.ErrFolderMissing) {
		return setupRead{}, errors.New(visibleControls(readProblem.Error()))
	}
	absolute, err := filepath.Abs(folder.Path)
	if err != nil {
		return setupRead{}, fmt.Errorf("find the factory folder: %w", err)
	}
	read := setupRead{folder: absolute, layers: layers, problems: []string{}}
	if tsuneConfig == nil {
		read.loaded, err = factory.LoadOver(factory.Shipped(), folder)
	} else {
		read.loaded, err = factory.LoadFor(folder, tsuneConfig.Server.EffectiveDefaultPipeline(), tsuneConfig.Repositories())
	}
	if err == nil {
		// A file can change between the two reads.
		err = readProblem
	}
	for _, problem := range eachProblem(err) {
		read.problems = append(read.problems, visibleControls(factory.WithoutDirectory(problem, folder.Path)))
	}
	return read, nil
}

// openSetup prints the problems, so that a person reads them before the files.
func openSetup(command *cobra.Command, options *commandOptions, args []string) (setupRead, []string, error) {
	folder, tsuneConfig, err := setupSource(command, options)
	if err != nil {
		return setupRead{}, nil, err
	}
	read, err := readSetup(folder, tsuneConfig)
	if err != nil {
		return setupRead{}, nil, err
	}
	if !read.loads() {
		fmt.Fprintln(options.stderr, "tsune: "+read.problemText())
	}
	if len(args) == 0 {
		return read, slices.Sorted(maps.Keys(read.layers.Sources)), nil
	}
	if _, found := read.layers.Sources[args[0]]; found {
		return read, args, nil
	}
	if !read.loads() && (len(read.layers.Sources) == 0 || read.layers.CouldNotRead(args[0])) {
		return read, nil, nil
	}
	return setupRead{}, nil, fmt.Errorf("there is no factory file %q. Run tsune setup show%s to list the files", args[0], setupFlags(command, options))
}

// eachProblem takes joined errors apart, because the text of one problem can
// have more than one line.
func eachProblem(err error) []error {
	if err == nil {
		return nil
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var problems []error
	for _, each := range joined.Unwrap() {
		problems = append(problems, eachProblem(each)...)
	}
	return problems
}
