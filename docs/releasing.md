# Releasing

The workflow [`Release`](../.github/workflows/release.yml) builds and publishes a release.

## Make a release

When the tests of `main` pass, write the new version, such as `1.2.3`, into the file [`VERSION`](../VERSION) and push that to `main`. The workflow [`Version`](../.github/workflows/version.yml) tags the commit with `v1.2.3` and starts `Release` on the tag. An agent on Outpost can do that too, because it only needs a push to `main`.

A tag that you push yourself also starts `Release`. Change `VERSION` with it, or the file says an older version:

```sh
git tag v1.2.3 <commit>
git push origin v1.2.3
```

`Release` then:

1. Runs the tests on all systems.
2. Builds the eight files with the options under [Reproducible builds](building.md#reproducible-builds). The macOS files are built on a Mac, then signed and notarized. For Linux, the window is a file of its own, which only works with the Outpost of the same version.
3. Starts each file on its own system.
4. Attests the files and publishes the release with `SHA256SUMS`, `attestations.jsonl` and `LICENSES.txt`.

Nothing is published if a step fails. When the cause was passing, such as a runner that GitHub didn't have free, use "Re-run failed jobs" on the run. A version such as `v1.2.3-rc.1` becomes a pre-release, which the steps in [installing.md](installing.md) and `outpost status` pass over.

## What comes to people by itself

Outposts that update themselves take a release once it has been out for a day. **Until then, a bad one can be taken back:** delete the release, or mark it as a pre-release. After that, only a newer release helps. An Outpost goes back by itself only when the new version doesn't start or doesn't connect.

- A new version has to start with the settings of the version before, and has to end with code 0 on SIGTERM.
- The earlier version asks a new one with `outpost version`, and with `{"do":"look"}` on its socket, where `state.link.state` has to become `connected`. Neither can change.
- Outpost checks attestations with one fixed version of the GitHub CLI. Its number and checksums are in [`check.go`](../internal/update/check.go). Take a newer one now and then, and before the certificates in it are too old to get the present ones.
- When the name of the workflow, of the repository or of a file of a release changes, Outposts that are out can't update themselves any more.

To try an update with a real release and a fake of GitHub's releases on Linux, run `OUTPOST_TEST_UPDATE=1 go test -v -timeout 25m ./cmd/outpost`. It has a home of its own and doesn't touch an Outpost that runs.

## Trial

Start the workflow by hand on a branch (Actions, Release, Run workflow), or push to the branch `release`. Everything is built and checked as for a release, with the version `0.0.0-dev`. Nothing is published or attested. The files are kept with the run for one day.

The macOS files are only signed in a trial that is started by hand on `main`. Elsewhere they are unsigned, and the run says so.

## Signing for macOS

The secrets are in the environment `signing` (Settings, Environments). Its deployment branches and tags are limited to the tag pattern `v*` and the branch `main`, so that workflows on other branches can't read them.

| Secret | Content |
| --- | --- |
| `MACOS_CERTIFICATE` | The Developer ID Application certificate as Apple gives it (`.cer`), in base64 |
| `MACOS_CERTIFICATE_KEY` | Its private key, in PEM format |
| `APPLE_API_KEY` | An App Store Connect API team key (`.p8`) with the role Developer |
| `APPLE_API_KEY_ID` | The ID of that key |
| `APPLE_API_ISSUER_ID` | The issuer ID of the team keys |

Without them, a release stops. A Developer ID certificate is valid for five years. Releases that were signed before it ran out stay valid.

Because a tag starts a release, and a new `VERSION` on `main` creates one, whoever can push to `main` can publish, and what they publish gets to the computers of people by itself. Limit who can do that, and who can create tags `v*` (Settings, Rules, Rulesets). `Version` has to be allowed to create them.

## Windows

The Windows files aren't signed. [installing.md](installing.md#windows) says what that means for people who install them.
