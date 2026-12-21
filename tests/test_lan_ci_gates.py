"""内网 PR 必查测试不能因用例缺失或跳过而误报成功。"""

import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]


class DatabaseGate(unittest.TestCase):
    # 用途 以不依赖数据库的独立 Go 包复现缺失、跳过和正常通过三种结果。
    # 参数 self 为测试上下文。
    # 返回值 无，测试筛选漏跑、跳过被计为通过或正常通过被拒绝时失败。
    def test_required_cases_must_all_pass(self):
        # 在主模块选择工具链，临时模块离线运行时不再按自身的版本请求下载。
        goroot = subprocess.check_output(["go", "env", "GOROOT"], cwd=ROOT, text=True).strip()
        env = dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local",
                   PATH=str(Path(goroot) / "bin") + os.pathsep + os.environ["PATH"])
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "go.mod").write_text("module gatefixture\n", encoding="utf-8")
            (root / "gate_test.go").write_text(
                'package gatefixture\nimport "testing"\n'
                '// TestReady 用途 模拟正常用例。\n// 参数 t 为测试上下文。\n// 返回值 无。\n'
                'func TestReady(t *testing.T) {}\n'
                '// TestSkipped 用途 模拟跳过。\n// 参数 t 为测试上下文。\n// 返回值 无。\n'
                'func TestSkipped(t *testing.T) {t.Skip("no test database")}\n',
                encoding="utf-8",
            )
            for cases, passes in [
                (["TestReady"], True),
                (["TestReady", "TestSkipped"], False),
                (["TestReady", "TestRemoved"], False),
            ]:
                with self.subTest(cases=cases):
                    run = subprocess.run(
                        ["bash", "-c", 'source "$1"; shift; run_required_tests . "$@"',
                         "gate", str(ROOT / "deploy/ci-report-review.sh"), *cases],
                        cwd=root, env=env,
                        capture_output=True, text=True, timeout=90,
                    )
                    self.assertEqual(run.returncode == 0, passes, run.stdout + run.stderr)


class TemporaryTools(unittest.TestCase):
    # 用途 验证临时工具下载损坏时更换来源，全数损坏则阻断后续解压。
    # 参数 self 为测试上下文。
    # 返回值 无，错误归档被接受或正确归档被拒绝时失败。
    def test_temporary_tools_require_pinned_hash(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            data = b"verified tool"
            (root / "valid").write_bytes(data)
            (root / "invalid").write_bytes(b"corrupt")
            transfer = root / "curl"
            transfer.write_text('#!/usr/bin/env bash\ncp "${@: -3:1}" "${!#}"\n', encoding="utf-8")
            transfer.chmod(0o700)
            env = dict(os.environ, PATH=str(root) + os.pathsep + os.environ["PATH"])
            command = ["bash", "-c", 'source "$1"; shift; download_checked "$@"',
                       "tools", str(ROOT / "deploy/ci-tools.sh"), "tool",
                       hashlib.sha256(data).hexdigest(), "invalid"]
            result = subprocess.run(command, cwd=root, env=env, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            subprocess.run([*command, "valid"], cwd=root, env=env, check=True)
            self.assertEqual((root / "tool").read_bytes(), data)


class NodeCache(unittest.TestCase):
    # 用途 在首次写入、损坏的预置缓存和损坏的用户缓存下验证摘要控制的取包行为。
    # 参数 self 为测试上下文。
    # 返回值 无，未复用有效缓存、复用损坏包或漏报下载失败时失败。
    def test_node_reuse_requires_correct_hash(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "source"
            source.write_bytes(b"verified archive")
            archive = "test.tar.gz"
            sha = hashlib.sha256(source.read_bytes()).hexdigest()
            env = dict(os.environ, GRADE_RELEASE_NODE_CACHE=str(root / "preseed"),
                       XDG_CACHE_HOME=str(root / "cache"))
            transfer = root / "curl"
            transfer.write_text('#!/usr/bin/env bash\ncp source "${!#}"\n', encoding="utf-8")
            transfer.chmod(0o700)
            env["PATH"] = str(root) + os.pathsep + env["PATH"]
            script = 'source "$1"; acquire_node "$2" "$3" "$PWD"'
            command = ["bash", "-c", script, "node", str(ROOT / "deploy/ci-web.sh"), archive, sha]
            subprocess.run(command, env=env, cwd=root, check=True)
            source.unlink()
            (root / archive).unlink()
            (root / "preseed").mkdir()
            (root / "preseed" / archive).write_bytes(b"broken")
            subprocess.run(command, env=env, cwd=root, check=True)
            self.assertEqual((root / archive).read_bytes(), b"verified archive")
            (root / archive).unlink()
            for entry in (root / "cache").rglob(archive):
                entry.write_bytes(b"tampered")
            source.write_bytes(b"invalid download")
            run = subprocess.run(command, env=env, cwd=root, capture_output=True)
            self.assertNotEqual(run.returncode, 0)
