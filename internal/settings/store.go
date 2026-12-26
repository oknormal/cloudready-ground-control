package settings

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

const largest = 1 << 20

// Store is the folder of Outpost. Agents must not get at anything in it.
type Store struct{ Folder string }

// ErrNone says that nothing was set up yet.
var ErrNone = errors.New("Outpost isn't set up on this computer")

// Place is where the files are: ~/.config/cloudready-outpost on Linux, ~/Library/Application Support/cloudready-outpost on a Mac, and
// %LocalAppData%\cloudready-outpost on Windows, where the other folder for settings can be copied to other computers. OUTPOST_HOME is another one.
func Place() (Store, error) {
	if own := os.Getenv("OUTPOST_HOME"); own != "" {
		if !filepath.IsAbs(own) {
			return Store{}, errors.New("OUTPOST_HOME has to be a full path")
		}
		return Store{filepath.Clean(own)}, nil
	}
	find := os.UserConfigDir
	if runtime.GOOS == "windows" {
		find = os.UserCacheDir // is %LocalAppData% itself
	}
	above, err := find()
	if err != nil {
		return Store{}, err
	}
	return Store{filepath.Join(above, "cloudready-outpost")}, nil
}

func (s Store) path(name string) string { return filepath.Join(s.Folder, name) }

func (s Store) File() string { return s.path("settings.json") }

// Docker is the folder for the programs and the images of the Docker that agents have. It can get large, so it isn't beside the settings, which people
// make copies of, but where programs keep what they can fetch again.
func (s Store) Docker() string {
	if usual, err := os.UserConfigDir(); err == nil && os.Getenv("OUTPOST_HOME") == "" && s.Folder == filepath.Join(usual, "cloudready-outpost") {
		if cache, err := os.UserCacheDir(); err == nil {
			return filepath.Join(cache, "cloudready-outpost")
		}
	}
	return s.Folder + "-docker"
}

// Outpost still takes over settings from this version on.
const oldest = 2

// before is the file as a version of Outpost with other settings left it: 2 is from before folders for products, 3 from before permissions for each person.
func (s Store) before(version int) string { return s.path(fmt.Sprintf("settings-%d.json", version)) }

func (s Store) Log() string    { return s.path("log") }
func (s Store) Socket() string { return s.path("socket") }
func (s Store) Starts() string { return s.path("starts.json") }

// Update has what is known about a newer version of Outpost, and what of it was fetched.
func (s Store) Update() string  { return s.path("update.json") }
func (s Store) Running() string { return s.path("running.lock") }

// Projects is where it is kept in which project the agents of each product worked last. Agents have a say in that, so it isn't in the settings.
func (s Store) Projects() string { return s.path("projects.json") }

// Moves has the projects that were moved into the folder of their product, and what is needed to bring them back.
func (s Store) Moves() string { return s.path("moves.json") }

// Drafts is how the names of folders begin in which Outpost before protocol 6 had a starting prompt edited. One can still be there, and goes with Outpost.
const Drafts = "prompt-"

// Agents has a folder for each agent that runs now.
func (s Store) Agents() string { return s.path("agents") }

func (s Store) credential() string { return s.path("credential") }
func (s Store) lock() string       { return s.path("settings.lock") }

// Load reads the settings. ErrNone says that there are none. A file that is broken is an error, and never becomes the defaults: those can allow more
// than the person did. Only what is missing in it gets its default, because an older version of Outpost didn't know it.
//
// A file of an earlier version becomes one of this version here. When that can't be written, the settings count all the same.
func (s Store) Load() (Settings, error) {
	found, old, err := s.load()
	if err == nil && old.data != nil {
		if now, err := s.Change(func(*Settings) error { return nil }); err == nil {
			return now, nil
		}
	}
	return found, err
}

// earlier is a file of an earlier version.
type earlier struct {
	version int
	data    []byte
}

// load gives the file too when it is of an earlier version. All that such a file has means the same now, and what isn't in it gets the default: nobody has
// permissions of their own, and the graphics card stays closed. So everyone may exactly what they could before.
func (s Store) load() (found Settings, old earlier, err error) {
	data, err := private.Read(s.File(), largest)
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, old, ErrNone
	}
	if err != nil {
		return Settings{}, old, err
	}
	// Two names are different since version 3. Someone who changes the file by hand can still write the earlier ones, and the later ones count
	in := struct {
		*Settings
		MostAgents *int    `json:"mostAgents"`
		Folder     *string `json:"folder"`
	}{Settings: new(Defaults())}
	var names map[string]jsontext.Value
	if err = json.Unmarshal(data, &in, json.RejectUnknownMembers(true)); err == nil {
		err = json.Unmarshal(data, &names)
	}
	if err == nil {
		found = *in.Settings
		if _, both := names["agentLimit"]; !both && in.MostAgents != nil {
			found.AgentLimit = *in.MostAgents
		}
		if _, both := names["commonFolder"]; !both && in.Folder != nil {
			found.CommonFolder = *in.Folder
		}
		if found.Version >= oldest && found.Version < version {
			found.Version, old = version, earlier{found.Version, data}
		}
		found.Prompt = tidy(found.Prompt) // somebody can have written it by hand
		err = found.check()
	}
	if err != nil {
		return Settings{}, earlier{}, fmt.Errorf("the settings in %s are broken: %w", s.File(), err)
	}
	return found, old, nil
}

// Allows is for filter.ForAgent. It reads the list each time, so a website that the person adds or removes counts at once, also for agents that run.
// When the settings are broken, no website is allowed.
func (s Store) Allows() func(website string) bool {
	return func(website string) bool {
		now, err := s.Load()
		return err == nil && filter.On(now.Websites, website)
	}
}

// Change reads the settings, changes them and writes them, while no other command can. When there are none yet, it starts with the defaults.
func (s Store) Change(change func(*Settings) error) (Settings, error) {
	if err := private.Folder(s.Folder); err != nil {
		return Settings{}, err
	}
	unlock, err := private.Lock(s.lock())
	if err != nil {
		return Settings{}, err
	}
	defer unlock()
	now, old, err := s.load()
	if errors.Is(err, ErrNone) {
		now, err = Defaults(), nil
	}
	if err == nil {
		err = change(&now)
	}
	if err == nil {
		err = now.check()
	}
	if err != nil {
		return Settings{}, err
	}
	data, err := json.Marshal(now, jsontext.WithIndent("  "))
	if err != nil {
		return Settings{}, err
	}
	if old.data != nil {
		if err := private.Write(s.before(old.version), old.data); err != nil {
			return Settings{}, err
		}
	}
	return now, private.Write(s.File(), append(data, '\n'))
}

// DropPrompt takes the starting prompt out of the settings, and before that out of those of an earlier version that are kept beside them.
func (s Store) DropPrompt() (Settings, error) {
	for of := oldest; of < version; of++ {
		data, err := private.Read(s.before(of), largest)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Settings{}, err
		}
		var all map[string]jsontext.Value
		if err := json.Unmarshal(data, &all); err != nil {
			return Settings{}, err
		}
		if all["prompt"] == nil {
			continue
		}
		delete(all, "prompt")
		if data, err = json.Marshal(all, jsontext.WithIndent("  "), json.Deterministic(true)); err != nil {
			return Settings{}, err
		}
		if err := private.Write(s.before(of), append(data, '\n')); err != nil {
			return Settings{}, err
		}
	}
	return s.Change(func(s *Settings) error { s.Prompt = ""; return nil })
}

// Credential is what this computer proves with that it is itself. It is empty when nobody is logged in.
func (s Store) Credential() (string, error) {
	sealed, err := private.Read(s.credential(), largest)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	secret, err := private.Unseal(sealed)
	if err != nil {
		return "", fmt.Errorf("the credential can't be read: %w", err)
	}
	return strings.TrimSpace(string(secret)), nil
}

// LogIn keeps the credential.
func (s Store) LogIn(credential string) error {
	if err := private.Folder(s.Folder); err != nil {
		return err
	}
	sealed, err := private.Seal([]byte(credential))
	if err != nil {
		return err
	}
	return private.Write(s.credential(), sealed)
}

// LogOut deletes the credential. The folder and the permissions stay.
func (s Store) LogOut() error { return remove(s.credential()) }

func remove(path string) error {
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Remove deletes all files of Outpost, and its folder. It only takes away what it knows, so a file of someone else is never lost.
func (s Store) Remove() error {
	names := []string{s.File(), s.before(2), s.before(3), s.credential(), s.Starts(), s.Projects(), s.Moves(), s.Update(), s.Log(), journal.Before(s.Log()), s.Socket(), s.Running(), s.lock(), s.Agents()}
	unfinished, _ := filepath.Glob(s.path(private.Unfinished + "*"))
	drafts, _ := filepath.Glob(s.path(Drafts + "*"))
	failed := []error{os.RemoveAll(filepath.Join(s.Docker(), "programs")), os.RemoveAll(filepath.Join(s.Docker(), "images")), remove(s.Docker())}
	for _, name := range drafts {
		failed = append(failed, os.RemoveAll(name))
	}
	for _, name := range append(append(names, unfinished...), s.Folder) {
		failed = append(failed, remove(name))
	}
	return errors.Join(failed...)
}

// Usable gives the full path of a folder that agents may work in, without links in it. It can have many projects in it, but not the home folder with its
// logins and settings, not a system folder, and nothing that Outpost or one of the programs is in: those run outside of the sandbox, so an
// agent must not be able to replace them.
func (s Store) Usable(folder string, programs ...string) (string, error) {
	full, err := filepath.Abs(folder)
	if err == nil {
		full, err = filepath.EvalSymlinks(full)
	}
	if err != nil {
		return "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", Show(full))
	}
	if err := s.refuses(full, programs); err != nil {
		return "", err
	}
	return full, nil
}

// New is Usable for a folder that isn't there yet. It gives where that would be, and makes nothing.
func (s Store) New(folder string, programs ...string) (string, error) {
	full, err := filepath.Abs(folder)
	if err != nil {
		return "", err
	}
	full = resolved(full)
	if err := s.refuses(full, programs); err != nil {
		return "", err
	}
	return full, nil
}

// refuses says why agents can't work in a folder, or nothing.
func (s Store) refuses(full string, programs []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	const instead = "Choose a folder for your projects, such as ~/dev"
	if filepath.Dir(full) == full || holds(full, home) {
		return fmt.Errorf("%s has your logins and settings in it. %s", Show(full), instead)
	}
	for _, own := range []string{s.Folder, s.Docker()} {
		if holds(own, full) || holds(full, own) {
			return fmt.Errorf("%s can't be used, because the settings of Outpost are there. %s", Show(full), instead)
		}
	}
	if name, private := privateFolder(home, full); private {
		return fmt.Errorf("%s is in %s, where programs keep logins and settings. %s", Show(full), name, instead)
	}
	if systemFolder(full) {
		return fmt.Errorf("%s is a folder of the system. %s", Show(full), instead)
	}
	for _, program := range programs {
		if program != "" && (holds(full, program) || holds(full, resolved(program))) {
			return fmt.Errorf("%s has the program %s in it, which runs outside of the sandbox, so an agent could replace it. Move the program, or choose another folder",
				Show(full), Show(program))
		}
	}
	return nil
}

// holds says whether path is the folder or something in it. It compares the files themselves, so that other upper and lower case, or another way to
// the same place, makes no difference.
func holds(folder, path string) bool {
	if inside(resolved(folder), resolved(path)) {
		return true
	}
	it, err := os.Stat(folder)
	if err != nil {
		return false
	}
	for {
		if other, err := os.Stat(path); err == nil && os.SameFile(it, other) {
			return true
		}
		above := filepath.Dir(path)
		if above == path {
			return false
		}
		path = above
	}
}

// privateFolder gives the folder right below the home folder that a path is in, when it is one of those for settings.
func privateFolder(home, path string) (string, bool) {
	it, err := os.Stat(home)
	if err != nil {
		return "", false
	}
	for above := filepath.Dir(path); above != path; path, above = above, filepath.Dir(above) {
		if other, err := os.Stat(above); err != nil || !os.SameFile(it, other) {
			continue
		}
		name := filepath.Base(path)
		same := func(a, b string) bool { return a == b }
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			same = strings.EqualFold
		}
		return "~" + string(filepath.Separator) + name, strings.HasPrefix(name, ".") || same(name, "Library") || same(name, "AppData")
	}
	return "", false
}

// systemFolder says whether the system keeps its own files there.
func systemFolder(path string) bool {
	// Nothing in these, and these themselves but not all that is in them
	whole := []string{"/usr", "/etc", "/private/etc", "/proc", "/sys", "/dev", "/boot", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/nix", "/snap",
		"/System", "/Library", "/Applications"}
	itself := []string{"/var", "/private", "/private/var", "/tmp", "/private/tmp", "/run", "/opt", "/srv", "/mnt", "/media", "/home", "/root", "/Users",
		"/Volumes"}
	if runtime.GOOS == "windows" {
		whole, itself = nil, []string{os.Getenv("SystemDrive") + `\Users`}
		for _, variable := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
			if folder := os.Getenv(variable); folder != "" {
				whole = append(whole, folder)
			}
		}
	}
	info, err := os.Stat(path)
	return slices.ContainsFunc(whole, func(folder string) bool { return holds(folder, path) }) ||
		err == nil && slices.ContainsFunc(itself, func(folder string) bool {
			other, failed := os.Stat(folder)
			return failed == nil && os.SameFile(info, other)
		})
}

// resolved follows the links in a path, as far as it is there.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	if above := filepath.Dir(path); above != path {
		return filepath.Join(resolved(above), filepath.Base(path))
	}
	return path
}

// Linked says whether something on the way from a folder to a path in it is a link. In a path that filepath.EvalSymlinks gave, that is only a junction of
// Windows: it leaves those as they are, and anyone can make one.
func Linked(folder, path string) bool {
	for ; path != folder && inside(folder, path); path = filepath.Dir(path) {
		if info, err := os.Lstat(path); err != nil || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return true
		}
	}
	return false
}

// inside says whether path is the folder or something in it.
func inside(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Show writes a path as people see it, with ~ for the home folder, and so that it fits in a message.
func Show(path string) string {
	if home, err := os.UserHomeDir(); err == nil {
		for _, home := range []string{home, resolved(home)} {
			if inside(home, path) {
				rel, _ := filepath.Rel(home, path)
				path = filepath.Join("~", rel)
				break
			}
		}
	}
	return protocol.Line(path, 400)
}
