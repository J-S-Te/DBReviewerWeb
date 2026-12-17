"""平台发布只负责已批准的审核服务接入，模型和计费操作留在独立服务。"""

from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from deploy import lan_reviewer as release


ROOT = Path(__file__).resolve().parents[1]
TEST_ENV = {
    "REVIEW_SERVICE_URL": "http://127.0.0.1:18446",
    "REVIEW_SERVICE_TOKEN": "t" * 48,
}


class FilingServiceRelease(unittest.TestCase):
    def test_private_credentials(self):
        """用途 验证发布只接受私有配置中的两项服务变量。
        参数 无。
        返回值 无，泄漏配置、密钥不完整或混入模型凭据时失败。
        """
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "reviewer.env"
            text = "".join(f"{key}={value}\n" for key, value in TEST_ENV.items())
            path.write_text(text)
            path.chmod(0o600)
            self.assertEqual(release.settings(path), TEST_ENV)
            link = path.with_suffix(".link")
            link.symlink_to(path)
            with self.assertRaises((OSError, ValueError)):
                release.settings(link)
            path.chmod(0o644)
            with self.assertRaises(ValueError):
                release.settings(path)
            path.chmod(0o600)
            for extra in ("DEEPSEEK_API_KEY=blocked", "REVIEW_SERVICE_TOKEN=again",
                          "GRADE_BUSINESS_DSN=blocked", "REVIEW_MODEL_CONFIG=/foreign"):
                path.write_text(text + extra)
                with self.assertRaises(ValueError):
                    release.settings(path)
            for value in ("", "REVIEW_SERVICE_TOKEN=short", "REVIEW_SERVICE_URL=https://host"):
                path.write_text(value)
                with self.assertRaises(ValueError):
                    release.settings(path)

    def test_probe_uses_filtered_environment(self):
        """用途 验证探针复用平台客户端，只向子进程传服务配置并传播失败。
        参数 无。
        返回值 无，偷传凭据、用旧模型命令或忽略非零退出时失败。
        """
        binary = Path("/fixture/grade-business")
        with patch.object(release.subprocess, "run") as run:
            release.probe(binary, TEST_ENV)
            args, kwargs = run.call_args
            self.assertEqual(args[0], [binary, "filing-reviewer-ready"])
            self.assertEqual(kwargs["env"], TEST_ENV)
            self.assertTrue(kwargs["check"])
            self.assertNotIn(TEST_ENV["REVIEW_SERVICE_TOKEN"], str(args))
            run.side_effect = subprocess.CalledProcessError(1, "fixture")
            with self.assertRaises(subprocess.CalledProcessError):
                release.probe(binary, TEST_ENV)

    def test_running_version_and_secrets(self):
        """用途 验证生效进程的版本、服务凭据和无旧模型密钥要求。
        参数 无。
        返回值 无，过期版本、并发修改或旧密钥留在平台进程中时失败。
        """
        root = Path("/fixture")
        revision = "a" * 40
        web = root / "web-releases" / (revision + ".ABCDEF")
        actual = dict(TEST_ENV, GRADE_BUSINESS_WEB_DIR=str(web), GRADE_BUSINESS_DSN="omit")
        with patch.object(release, "service_environment", return_value=actual), \
                patch.object(release, "probe") as probe:
            release.verify(root, revision, TEST_ENV)
            probe.assert_called_once_with(root / "grade-business", TEST_ENV)
            for changes in (
                {"GRADE_BUSINESS_WEB_DIR": str(root / "other" / web.name)},
                {"GRADE_BUSINESS_WEB_DIR": str(web.parent / ("b" * 40 + ".ABCDEF"))},
                {"REVIEW_SERVICE_TOKEN": "v" * 48},
                {"DEEPSEEK_API_KEY": "blocked"},
                {"REVIEW_TEXT_API_KEY": "blocked"},
            ):
                with patch.object(release, "service_environment", return_value=dict(actual, **changes)):
                    with self.assertRaises(ValueError):
                        release.verify(root, revision, TEST_ENV)
            self.assertEqual(probe.call_count, 1)

    def test_deploy_boundary(self):
        """用途 确认内网、容器和手工探针均已停止旧版模型配置迁移与计费命令。
        参数 无。
        返回值 无，新平台遗漏检查、携带模型凭据或绕开回滚时失败。
        """
        lan = (ROOT / "deploy/ubuntu.sh").read_text()
        self.assertLess(lan.index("lan_reviewer.py\" check"), lan.index("start_database\n"))
        self.assertLess(lan.index("if check_release;"), lan.index("lan_reviewer.py\" verify"))
        self.assertIn("UnsetEnvironment=GRADE_BUSINESS_FILING_AI_CONFIG", lan)
        self.assertIn("EnvironmentFile=%s/reviewer.env", lan)
        self.assertNotIn("lan_filing_model.py", lan)
        compose = (ROOT / "deploy/compose.github-test.yaml").read_text()
        # 内网在受限的环境文件中指定服务地址，云端由只读路由切换实例。
        sample = (ROOT / "deploy/reviewer.env.example").read_text()
        self.assertEqual(release.REQUIRED, set(TEST_ENV))
        for key in TEST_ENV:
            self.assertIn(f"\n{key}=", sample)
        self.assertIn("FILING_REVIEWER_ENABLED: ${FILING_REVIEWER_ENABLED:-true}", compose)
        self.assertIn("FILING_REVIEWER_ROUTE: /run/filing-reviewer/current", compose)
        self.assertIn(":/run/filing-reviewer:ro", compose)
        self.assertIn("REVIEW_SERVICE_TOKEN: ${REVIEW_SERVICE_TOKEN:-}", compose)
        self.assertNotIn("REVIEW_SERVICE_URL:", compose)
        self.assertNotIn("DEEPSEEK_", compose)
        cloud = (ROOT / "deploy/github-test.sh").read_text()
        self.assertIn("filing-reviewer-ready", cloud)
        self.assertNotIn("verify_deepseek_key", cloud)
        workflows = "\n".join(p.read_text() for p in (ROOT / ".gitea/workflows").glob("*.yml"))
        self.assertIn("lan_reviewer.py", workflows)
        self.assertNotIn("lan_filing_model.py", workflows)
        self.assertNotIn("observe_source_reads", workflows)
