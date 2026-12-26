package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Repository is where releases are made.
const Repository = "oknormal/cloudready-outpost"

// Downloads is where the files of a release are, below its tag. tools is the same for those of gh.
const (
	Downloads = "https://github.com/" + Repository + "/releases/download"
	tools     = "https://github.com/cli/cli/releases/download"
)

// Whether a file is what the release workflow of Repository built is checked by gh, as in docs/installing.md. It is fetched for each update and not kept, and it
// is always this one: its checksums are here, so what comes with an Outpost whose attestation was right is what checks the next one. gh brings the
// certificates that it starts to trust from with it, and gets the present ones from Sigstore and GitHub, signed with those. A login isn't needed.
//
// To take a newer one, copy the lines from gh_<version>_checksums.txt of its release.
const ghVersion = "2.108.0"

var ghSums = map[string]string{
	"gh_2.108.0_linux_amd64.tar.gz": "09e70fd99387e52be0194131aafbac111d3404970ccc0a936f77654bba5f691e",
	"gh_2.108.0_linux_arm64.tar.gz": "46bb1b078dc84ce817b6a14dc1eeb3e1d7c7e6c16f61a84b73ed8a2f4466df02",
	"gh_2.108.0_macOS_amd64.zip":    "6cbee34b495083414c5d24539741b1cd0628ac96f8ee1007ca205f1a4a3f50c4",
	"gh_2.108.0_macOS_arm64.zip":    "1d64e18a3b08c9c22109179b4c7e71efee59851afdcf36a67f0dbedbb77dc509",
	"gh_2.108.0_windows_amd64.zip":  "fbf16c540c4c167fd0b55da15e52cd62ee47a36bdb54e3092583699eff301ef7",
	"gh_2.108.0_windows_arm64.zip":  "b5c83ab9c836e89ebbe779902495565903b9eddf98688c7bf4af8898693c087e",
}

const (
	largestProgram = 200 << 20
	largestText    = 4 << 20
	checking       = 3 * time.Minute // for one run of gh or codesign
)

// Release gets the files of a release and checks them.
type Release struct {
	// Downloads is the constant with that name, except in tests.
	Downloads string
	// Attested says whether a file has an attestation from the release workflow for this tag. Without it, gh does. There is no way around it.
	Attested func(ctx context.Context, folder, file, bundle, tag string) error
}

// ErrRefused says that a file isn't what it should be. Anything else is that it couldn't be found out.
var ErrRefused = errors.New("a check failed")

// Get has the programs of a version in a folder, which is new and which only this uses, and gives their checksums by the names that they have there. All of
// them were checked. When one isn't right, or that can't be found out, there is an error and none of them may be used.
func (r Release) Get(ctx context.Context, version, folder string, window bool) (map[string]string, error) {
	tag := "v" + version
	from := r.Downloads + "/" + tag + "/"
	// What is downloaded is untrusted until it was checked, so it is in a folder of its own, away from the program that checks it
	came := filepath.Join(folder, "downloads")
	if err := os.Mkdir(came, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(came)
	sums, bundle := filepath.Join(came, "SHA256SUMS"), filepath.Join(came, "attestations.jsonl")
	if _, err := fetch(ctx, from+"SHA256SUMS", sums, largestText); err != nil {
		return nil, err
	}
	if _, err := fetch(ctx, from+"attestations.jsonl", bundle, largestText); err != nil {
		return nil, err
	}
	attested := r.Attested
	if attested == nil {
		attested = attestedByGh
	}
	is := map[string]string{}
	for _, one := range assets(window) {
		file := filepath.Join(came, one.asset)
		sum, err := fetch(ctx, from+one.asset, file, largestProgram)
		if err != nil {
			return nil, err
		}
		listed, err := listedIn(sums, one.asset)
		if err != nil {
			return nil, err
		}
		if sum != listed {
			return nil, fmt.Errorf("%w: the checksum of %s is wrong", ErrRefused, one.asset)
		}
		if err := attested(ctx, folder, file, bundle, tag); err != nil {
			return nil, fmt.Errorf("the attestation of %s: %w", one.asset, err)
		}
		if err := signed(ctx, file); err != nil {
			return nil, fmt.Errorf("the signature of %s: %w", one.asset, err)
		}
		if err := os.Chmod(file, 0o755); err != nil {
			return nil, err
		}
		if err := os.Rename(file, filepath.Join(folder, one.name)); err != nil {
			return nil, err
		}
		is[one.name] = sum
	}
	return is, nil
}

type asset struct{ asset, name string }

// assets are the files of a release for this system, and what they are called here.
func assets(window bool) []asset {
	of := runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		return []asset{{"outpost-" + of + ".exe", "outpost.exe"}}
	}
	all := []asset{{"outpost-" + of, "outpost"}}
	if window {
		all = append(all, asset{"outpost-window-" + of, "outpost-window"})
	}
	return all
}

// listedIn gives the checksum of a file as SHA256SUMS has it, once and only once.
func listedIn(sums, name string) (string, error) {
	data, err := os.ReadFile(sums)
	if err != nil {
		return "", err
	}
	found := ""
	for line := range strings.Lines(string(data)) {
		if parts := strings.Fields(line); len(parts) == 2 && strings.TrimPrefix(parts[1], "*") == name {
			if found != "" {
				return "", fmt.Errorf("%w: %s has two checksums", ErrRefused, name)
			}
			found = strings.ToLower(parts[0])
		}
	}
	if found == "" {
		return "", fmt.Errorf("%w: there is no checksum of %s", ErrRefused, name)
	}
	return found, nil
}

// fetch downloads something, and gives its checksum.
func fetch(ctx context.Context, address, to string, most int64) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "outpost")
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s couldn't be downloaded: %s", path.Base(address), answer.Status)
	}
	file, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(answer.Body, most+1))
	if err == nil && n > most {
		err = errors.New("it is too large")
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return "", fmt.Errorf("%s couldn't be downloaded: %w", path.Base(address), err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func sumOf(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// attestedByGh has the constraints of docs/installing.md: this repository, its release workflow, the tag of the release, and a runner of GitHub.
func attestedByGh(ctx context.Context, folder, file, bundle, tag string) error {
	own := filepath.Join(folder, "gh")
	program := filepath.Join(own, "gh")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if _, err := os.Stat(program); err != nil {
		if err := getGh(ctx, own, program); err != nil {
			return fmt.Errorf("it can't be checked: %w", err)
		}
	}
	return verify(ctx, program, own, file, bundle, tag)
}

func verify(ctx context.Context, program, own, file, bundle, tag string) error {
	ctx, done := context.WithTimeout(ctx, checking)
	defer done()
	command := exec.CommandContext(ctx, program, "attestation", "verify", file, "--repo", Repository, "--bundle", bundle,
		"--signer-workflow", Repository+"/.github/workflows/release.yml", "--source-ref", "refs/tags/"+tag, "--deny-self-hosted-runners")
	command.Dir = own
	command.WaitDelay = 5 * time.Second
	hidden(command)
	// Nothing of the person's own gh counts, such as a login or another GitHub, and nothing of this stays
	command.Env = []string{"HOME=" + own, "USERPROFILE=" + own, "TMPDIR=" + own, "TEMP=" + own, "TMP=" + own, "GH_CONFIG_DIR=" + filepath.Join(own, "config"),
		"XDG_CACHE_HOME=" + filepath.Join(own, "cache"), "XDG_STATE_HOME=" + filepath.Join(own, "state"), "XDG_DATA_HOME=" + filepath.Join(own, "data"),
		"LOCALAPPDATA=" + filepath.Join(own, "cache"), "APPDATA=" + filepath.Join(own, "config"),
		"GH_NO_UPDATE_NOTIFIER=1", "GH_PROMPT_DISABLED=1", "GH_TELEMETRY=false", "DO_NOT_TRACK=true"}
	for _, name := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "SystemRoot"} {
		if value, ok := os.LookupEnv(name); ok {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	said, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %w. %s", ErrRefused, err, shortened(said))
	}
	return nil
}

func shortened(said []byte) string {
	text := strings.Join(strings.Fields(strings.ToValidUTF8(string(said), "?")), " ")
	if letters := []rune(text); len(letters) > 300 {
		text = string(letters[:300]) + "…"
	}
	return text
}

// getGh takes only that one program out of what it downloads.
func getGh(ctx context.Context, own, program string) error {
	if err := os.MkdirAll(own, 0o700); err != nil {
		return err
	}
	system, kind := runtime.GOOS, ".zip"
	switch system {
	case "linux":
		kind = ".tar.gz"
	case "darwin":
		system = "macOS"
	}
	name := "gh_" + ghVersion + "_" + system + "_" + runtime.GOARCH
	want := ghSums[name+kind]
	if want == "" {
		return errors.New("there is no gh for this computer")
	}
	packed := filepath.Join(own, "packed"+kind)
	defer os.Remove(packed)
	sum, err := fetch(ctx, tools+"/v"+ghVersion+"/"+name+kind, packed, largestProgram)
	if err != nil {
		return err
	}
	if sum != want {
		return fmt.Errorf("%w: the checksum of %s is wrong", ErrRefused, name+kind)
	}
	if err := unpack(packed, name, program); err != nil {
		return fmt.Errorf("gh can't be unpacked: %w", err)
	}
	return nil
}

func unpack(packed, name, program string) error {
	write := func(from io.Reader) error {
		to, err := os.OpenFile(program, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
		if err != nil {
			return err
		}
		_, err = io.Copy(to, io.LimitReader(from, largestProgram))
		return errors.Join(err, to.Close())
	}
	if strings.HasSuffix(packed, ".zip") {
		all, err := zip.OpenReader(packed)
		if err != nil {
			return err
		}
		defer all.Close()
		for _, one := range all.File {
			if one.Name == name+"/bin/gh" || one.Name == "bin/gh.exe" || one.Name == name+"/bin/gh.exe" {
				from, err := one.Open()
				if err != nil {
					return err
				}
				defer from.Close()
				return write(from)
			}
		}
		return errors.New("it isn't in there")
	}
	file, err := os.Open(packed)
	if err != nil {
		return err
	}
	defer file.Close()
	plain, err := gzip.NewReader(bufio.NewReader(file))
	if err != nil {
		return err
	}
	for all := tar.NewReader(plain); ; {
		one, err := all.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("it isn't in there")
		}
		if err != nil {
			return err
		}
		if one.Name == name+"/bin/gh" && one.Typeflag == tar.TypeReg {
			return write(all)
		}
	}
}
