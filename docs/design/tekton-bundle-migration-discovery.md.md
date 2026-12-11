# Discovering Tekton bundle migrations in the destination registry

## Context

A Tekton bundle can reference a migration script published as a separate OCI
artifact in the same repository. To reuse a script, the build must find its
artifact in the repository where it will push the bundle.
The Bash `tkn-bundle` Task removes the registry from `IMAGE` and sends a request to `https://quay.io/api/v1/repository/<repository>/tag/`.
For example, a build targeting `registry.example.org/team/build:v2` looks up
`team/build` on Quay.

The script requests a single page of up to five active migration tags for the
Task version (`limit=5`). Parallel builds can publish the same migration more
than once. A matching tag on a later page is never examined. [Catalog tag query][catalog-lookup]

Within that page, Bash reuses the first tag matching the version and script
checksum whose timestamp suffix contains one or more decimal digits
(`[0-9]+`). Any such value qualifies. If the suffix is missing or contains
anything other than digits, Bash skips that tag and checks the next one.
If none qualify, it pushes the script to the repository in `IMAGE` with the
current Unix time in seconds as the suffix and computes the manifest digest
from the manifest exported by ORAS.

`konflux-build-cli tkn-bundle push` uses the registry and repository from
`--image` for both discovery and publication. It keeps the catalog Task's tag
format, so existing migrations in the destination repository can be reused.
The bundle records the selected migration in its [manifest annotations](#results-contract).

## How migration discovery works

1. **Locate the script.** The CLI reads `app.kubernetes.io/version`
   from the first selected manifest file, or from the rendered output for
   Kustomize. It looks for `migrations/<version>.sh` beside the first
   original file. A Task missing its required version label fails during
   preparation. A Pipeline with no version, or a Task with no script for its
   version, proceeds without migration annotations.
2. **Find a reusable artifact.** The CLI hashes the script bytes with SHA-256.
   It lists the destination repository's tags through the OCI Distribution
   endpoint `GET /v2/<repository>/tags/list`. The `go.podman.io/image/v5`
   client uses its configured registry credentials and follows pagination.
   Among tags with the literal prefix `migration-<version>-<script-sha256>-`,
   the CLI skips any tag whose suffix is missing or cannot be parsed as a
   base-10 integer. It chooses the greatest timestamp among the remaining
   tags, fetches that tag's manifest, and records the SHA-256 digest of the
   manifest bytes in the bundle's `dev.konflux-ci.task.migration.digest` annotation.
3. **Publish on a miss.** If the listing contains no match or the registry
   returns `NAME_UNKNOWN` for a missing repository, the CLI selects credentials
   for the destination from the Docker config. It runs `oras push` with the
   script's basename, tags the artifact
   `migration-<version>-<script-sha256>-<unix-seconds>`, sets the manifest
   annotation `dev.konflux-ci.task.is-migration=true`, and reads the manifest
   digest from ORAS.

### How the CLI removes the Quay dependency

The catalog Task uses Quay’s API to see which migration tags exist, and which manifest digest belongs to the selected tag.
It sends that request to quay.io even when the bundle is being pushed to another registry.

The CLI gets both answers from the repository specified by `--image`, using the
standard OCI Distribution API. For `--image registry.example.org/team/build:v2`,
it uses two endpoints on `registry.example.org`.

1. `GET /v2/team/build/tags/list` lists the repository’s tags. The CLI follows pagination and selects the newest tag matching the Task version and script checksum. [OCI tag listing][distribution]
2. `GET /v2/team/build/manifests/<selected-tag>` retrieves the migration manifest. The CLI hashes the manifest bytes to obtain the digest it records on the bundle.

If no tag matches, the CLI publishes the migration with ORAS to that same repository. Quay remains a supported destination and uses the same lookup path as other registries.

## Results contract

When a migration is reused or published, the CLI adds two string
annotations to the bundle manifest.

* `dev.konflux-ci.task.migration.tag` names the migration tag in the bundle's
  repository. The SHA-256 checksum in this tag identifies the script bytes.
* `dev.konflux-ci.task.migration.digest` identifies the migration manifest.
  A consumer can fetch the artifact at `<bundle-repository>@<migration-digest>`.

The CLI's `image_url`, `image_digest`, and `image_ref` results describe the
bundle itself. The catalog Task exposes these as `IMAGE_URL`, `IMAGE_DIGEST`,
and `IMAGE_REF`.

## Examples

* **Same script.** Task `1.2.3` changes a step image. If the tag for its
  unchanged `migrations/1.2.3.sh` is visible, the new bundle reuses the
  migration tag and digest.
* **Changed script.** Task `1.2.3` adds a command to `migrations/1.2.3.sh`.
  If no tag matches the new checksum, the CLI publishes the updated script
  and records its new tag and manifest digest.
* **Overlapping builds.** Task `1.2.3` adds a command to `migration/1.2.3.sh`.
  Two commits other commits are then added to a branch in quick succession, 
  causing two pipelines to run concurrently. The pipelines produce 
  two artifacts with the same version hash and different timestamps. 
  The image with the later timestamp will be used.

## Constraints

* The CLI needs permission to list tags and read the selected manifest.
  Listing errors other than `NAME_UNKNOWN`, including access denial, and
  errors fetching the selected manifest stop the command before the bundle push.
* Discovery reads every tag page, so its cost grows with the repository's tag
  count.
* Reuse depends on what the registry lists at lookup time. A cached listing
  or two overlapping builds can cause the same script to be published again.
  Once both tags are visible, the greatest timestamp wins.

[catalog-lookup]: https://github.com/konflux-ci/container-build-catalog/blob/4209cb523d2bac939b9f6eb4b72b1412a555ac41/task/tkn-bundle/tkn-bundle.yaml#L289-L292
[distribution]: https://github.com/opencontainers/distribution-spec/blob/v1.1.1/spec.md#listing-tags
