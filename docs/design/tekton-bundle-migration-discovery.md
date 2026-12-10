# Discovering Tekton bundle migrations in the destination registry

## Context

A Tekton bundle can reference a migration script published as a separate OCI
artifact in the same repository.
The Bash `tkn-bundle` Task removes the registry from `IMAGE` and sends 
a request to `https://quay.io/api/v1/repository/<repository>/tag/`.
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
`--image` to publish the migration. It keeps the catalog Task's tag format
by using `-0` as a placeholder until downstream tools can parse migration
tags without a timestamp.
The bundle records the pushed migration in its [manifest annotations](#results-contract).

## How migration discovery works

1. **Locate the script.** The CLI reads `app.kubernetes.io/version`
   from the first selected manifest file, or from the rendered output for
   Kustomize. It looks for `migrations/<version>.sh` beside the first
   original file. A Task missing its required version label fails during
   preparation. A Pipeline with no version, or a Task with no script for its
   version, proceeds without migration annotations.
2. **Build the migration tag.** The CLI hashes the script bytes with SHA-256
   and uses the tag `migration-<version>-<script-sha256>-0`.
3. **Push the artifact.** The CLI selects credentials for the destination
   from the Docker config and runs `oras push` without first checking whether
   the artifact exists. It uses the script's basename, sets the manifest
   annotation `dev.konflux-ci.task.is-migration=true`, and reads the manifest
   digest from ORAS. The push creates the artifact if it is missing. To keep
   the manifest digest stable across pushes of the same script, 
   the CLI overrides the timestamp that ORAS sets to the current time by passing
   `--annotation org.opencontainers.image.created=1970-01-01T00:00:00Z` to ORAS push.

### How the CLI removes the Quay dependency

When a bundle is rebuilt with an unchanged migration script, the catalog Task
tries to reuse the published migration. It knows the Task version and script
checksum, but the tag also contains the time of the earlier push. Even when
the destination is another registry, the script queries `quay.io` with
`filter_tag_name=like:migration-<version>-%` to select tags by prefix.
It checks the checksum in the returned tag names to find the tag and manifest
digest to reuse.

The OCI Distribution Specification does not define a server-side filter for
tag names. Relying on Quay's `filter_tag_name` parameter ties the catalog
script's migration lookup to Quay's API. [OCI tag listing][oci-tags]

The fixed `-0` suffix lets the CLI construct the full tag locally. For
`--image registry.example.org/team/build:v2`, it pushes directly to
`registry.example.org/team/build` and records the manifest digest returned
by ORAS. If the script already has a timestamped catalog tag, the first CLI
build publishes it under the `-0` tag. Subsequent CLI builds with the same
Task version and script push to that same tag. With the creation timestamp
fixed, ORAS returns the same manifest digest each time. 

## Results contract

After the migration push succeeds, the CLI adds two string
annotations to the bundle manifest.

* `dev.konflux-ci.task.migration.tag` names the migration tag in the bundle's
  repository. The SHA-256 checksum in this tag identifies the script bytes.
* `dev.konflux-ci.task.migration.digest` identifies the migration manifest.
  A consumer can fetch the artifact at `<bundle-repository>@<migration-digest>`.

The CLI's `image_url`, `image_digest`, and `image_ref` results describe the
bundle itself. The catalog Task exposes these as `IMAGE_URL`, `IMAGE_DIGEST`,
and `IMAGE_REF`.

## Examples

* **Same script.** Task `1.2.3` changes a step image. Pushing its unchanged
  `migrations/1.2.3.sh` again leaves the migration tag pointing to the same digest.
* **Changed script.** Editing `migrations/1.2.3.sh` changes its checksum. The
  CLI pushes the edited script under the new tag and records the tag and
  manifest digest in the bundle.
* **Overlapping builds.** Two pipelines concurrently push the same
  `migrations/1.2.3.sh`. Both push the same artifact under the same tag
  and record the same manifest digest.

## Constraints

* The CLI needs permission to push to the destination repository, even when
  the migration is already present. A failed migration push stops the bundle push.
* Idempotent pushes require identical manifest bytes for the same script
  and version, including any creation timestamp in the manifest.

## Notes

Catalog CI rejects edits to migration scripts that have already been merged.
For a follow-up migration to `1.2.3`, bump the Task version to `1.2.4` and
add `migrations/1.2.4.sh`. [Catalog CI check](https://github.com/konflux-ci/container-build-catalog/blob/main/hack/validate-migration.sh#L297-L300)

[catalog-lookup]: https://github.com/konflux-ci/container-build-catalog/blob/4209cb523d2bac939b9f6eb4b72b1412a555ac41/task/tkn-bundle/tkn-bundle.yaml#L289-L292
[oci-tags]: https://github.com/opencontainers/distribution-spec/blob/v1.1.1/spec.md#listing-tags
