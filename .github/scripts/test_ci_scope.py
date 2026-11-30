import unittest

from ci_scope import ALL_SCOPES, affected_jobs, changed_paths


class CiScopeTests(unittest.TestCase):
    def test_docs_only_triggers_landing(self):
        self.assertEqual(affected_jobs(["docs/quickstart.md"]), {"fbs_landing"})

    def test_root_and_component_readmes_skip_builds(self):
        self.assertEqual(
            affected_jobs(["README.md", "LICENSE", "fbs-web/README.md", "fbs-cli/AGENTS.md"]),
            set(),
        )

    def test_backend_source_triggers_core_and_docker(self):
        self.assertEqual(
            affected_jobs(["fbs-core/internal/s3/routes.go"]),
            {"fbs_core", "docker"},
        )

    def test_backend_test_only_skips_docker(self):
        self.assertEqual(
            affected_jobs(["fbs-core/internal/s3/object_handlers_test.go"]),
            {"fbs_core"},
        )

    def test_each_surface_maps_independently(self):
        self.assertEqual(affected_jobs(["fbs-web/src/routes/+page.svelte"]), {"fbs_web", "docker"})
        self.assertEqual(affected_jobs(["fbs-web/tests/fbs-031.test.ts"]), {"fbs_web"})
        self.assertEqual(affected_jobs(["fbs-cli/src/api.rs"]), {"fbs_cli"})
        self.assertEqual(affected_jobs(["fbs-landing/src/lib/docs.ts"]), {"fbs_landing"})
        self.assertEqual(affected_jobs(["Dockerfile"]), {"docker"})

    def test_ci_workflow_and_unknown_root_files_fail_open(self):
        self.assertEqual(affected_jobs([".github/workflows/ci.yml"]), ALL_SCOPES)
        self.assertEqual(affected_jobs([".github/scripts/ci_scope.py"]), ALL_SCOPES)
        self.assertEqual(affected_jobs(["some-new-root-config.toml"]), ALL_SCOPES)

    def test_docker_publish_workflow_only_triggers_docker(self):
        self.assertEqual(
            affected_jobs([".github/workflows/docker-publish.yml"]),
            {"docker"},
        )

    def test_zero_base_sha_falls_back_to_none(self):
        self.assertIsNone(changed_paths("0" * 40, "abc123"))
        self.assertIsNone(changed_paths("", "abc123"))


if __name__ == "__main__":
    unittest.main()
