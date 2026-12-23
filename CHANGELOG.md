# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## Unreleased

### Added

- image source-container-build: Support `--quay-image-expires-after` to add
  Quay's expiration label to the source image.

## 1.2.1 - 2026-12-15

### Fixed

- image source-container-build: When `--base-images` is not set and the
  registry authentication file is missing or holds no credential for the binary
  image, the SBOM is now downloaded anonymously instead of being skipped. A
  public binary image gets the sources of its base image again, as it did with
  the `source-build` task before it moved to this command.

### Changed

- Base image updated to task-runner 5.0.0. It is a re-release of 4.1.0 with no
  changes, so the image contents are the same as in 1.2.0.

## 1.2.0 - 2026-12-10

### Added

- build: new `--rpm-signatures-output` flag. Use this to write a JSON file listing
  the RPMs in the built image and their signatures to the specified path.
  [ADR 72] defines the file format.

[ADR 72]: https://github.com/konflux-ci/architecture/blob/main/ADR/0072-rpm-signature-policy-via-conforma-on-the-image-sbom.md

## 1.1.1 - 2026-12-09

### Changed

- Base image updated to task-runner 4.1.0.

## 1.1.0 - 2026-12-08

### Added

- image source-container-build: New subcommand that builds the source container
  image accompanying a binary image, replacing the Python `source-build` task.

## 1.0.1 - 2026-10-20

### Changed

- build: Stop searching for the `cachi2.env` file in the prefetch directory.
- build: Temporarily mount hardcoded Cachi2 resources for backwards compatibility.

## 1.0.0 - 2026-10-12

First SemVer release of the existing CLI. Images were already published as
`latest` and git-SHA tags; this version is also tagged `1.0.0`.
