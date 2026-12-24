# M2 slice 2D (closure): plan review

**Date:** 2026-12-24. Checked with four full builds of the AMI, two real
instances, and the docs of [BuildKit](https://github.com/moby/buildkit/blob/master/docs/build-repro.md)
and the [Ubuntu snapshot service](https://ubuntu.com/server/docs/how-to/software/snapshot-service/).
It refines slice 2D of the [M2 plan](2026-11-13-m2-real-machines.md).

**Goal:** the last roadmap box ("The AMI builds reproducibly in CI and is
referenced by digest"), the M2 demo as a test and a page, and M2 closed.

## Problems found

| # | Problem | Resolution |
|---|---|---|
| E1 | Every instance has the same `/etc/machine-id`, because installing the packages bakes one into the image. EC2 instances each have their own, and some software (Kubernetes, systemd) identifies a machine by it | The image has an empty file, so systemd fills it on first boot. `tests/ami-smoke.sh` compares two instances and a restart |
| E2 | The plan pins the base image and the timestamps, but packages come from an archive that changes daily, so two builds a day apart differ | The build installs from a dated snapshot of the Ubuntu archive, which apt on 24.04 supports itself (`APT::Snapshot`). The date, the base image's digest and `SOURCE_DATE_EPOCH` stand together at the top of the Dockerfile and are updated together |
| E3 | `SOURCE_DATE_EPOCH` alone does not change file times inside the layers | The exporter option `rewrite-timestamp=true` (BuildKit 0.13) |
| E4 | With all that, one layer still differed: apt, dpkg and alternatives logs, the `ldconfig` cache, the machine ID, and SSH host keys that a later step deletes | The same `RUN` that installs the packages removes them |
| E5 | The snapshot service requires HTTPS, and the base image has no CA certificates | A build stage installs `ca-certificates`; the snapshot step mounts its bundle. Nothing of that stage enters the image, and apt verifies the archive's signatures as always |
| E6 | The roadmap's demo installs nginx through user data, but instances have no internet access before M3 | **Open: the maintainer decides.** Recommended: `python3 -m http.server`, which the AMI has, and nginx in M3's demo |

With E2 to E5, two builds without a cache gave the same image ID and
byte-identical archives.

## Resolved open points

| Open point | Resolution |
|---|---|
| What CI compares | A job runs `make ami-check`: two builds with `--no-cache`, then a comparison of the image IDs (about 3 minutes). It runs beside the other jobs |
| "Referenced by digest" | Already true since 2B-1: `dist/amis.json` names the image by its config digest, the `ami-` ID derives from it, and instances run the image by ID. The base image's digest completes it |
| Same bytes on every machine? | Not promised. Another BuildKit version may compress layers differently. The check proves that nothing in the build depends on time or chance |
| Security updates | Packages stay at the snapshot's date until someone moves it. DEVELOPMENT says how, and RISKS records it. Moving the date is a normal PR |
| Snapshot service outage | `Acquire::Retries` covers short ones. A long one blocks image builds, not running appliances |
| The demo test | `tests/m2-e2e.sh`, last in `make e2e` next to the M1 demo, runs the commands of `docs/demos/M2.md`: key pair, user data, `curl` by private name, stop and start. The VPC needs `--enable-dns-hostnames`, because that defaults to false |
