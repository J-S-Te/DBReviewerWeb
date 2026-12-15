import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from deploy import lan_filing_model as release


class FilingModelRelease(unittest.TestCase):
    def test_migrate_and_restore(self):
        """用途 验证模型迁移仅更改目标字段，能够按原字节和权限恢复。
        参数 无。
        返回值 无。
        """
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            config = root / "config"
            config.mkdir()
            txn = root / "txn"
            txn.mkdir()
            path = config / "filing-audit.deepseek.local.json"
            old = {"api_key": "fixture", "model": "previous", "vision_model": "previous",
                   "include_images": True, "max_tokens": 12000}
            before = json.dumps(old).encode()
            path.write_bytes(before)
            path.chmod(0o640)
            release.prepare(root, txn, path, {"DEEPSEEK_VISION_MODEL": "previous"})
            self.assertEqual(path.read_bytes(), before)
            self.assertEqual((txn / "vision.env").read_text().strip(),
                             "DEEPSEEK_VISION_MODEL=DeepSeek-V4.1-Flash")
            release.switch(root, txn)
            self.assertEqual(json.loads(path.read_text()), dict(
                old, model="DeepSeek-V4.1-Flash", vision_model="DeepSeek-V4.1-Flash"))
            self.assertEqual(path.stat().st_mode & 0o777, 0o640)
            release.restore(root, txn)
            self.assertEqual(path.read_bytes(), before)

    def test_foreign_config(self):
        """用途 确认自定义模型端点和非发布目录不被覆写。
        参数 无。
        返回值 无。
        """
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            txn = root / "txn"
            txn.mkdir()
            (root / "config").mkdir()
            custom = root / "config" / "custom.json"
            custom.write_text('{"text":{"provider":"openai-compatible"}}')
            release.prepare(root, txn, custom, {})
            self.assertFalse((txn / "next-model").exists())
            release.prepare(root, txn, custom, {"DEEPSEEK_BASE_URL": "https://example.invalid"})
            self.assertFalse((txn / "next-model").exists())
            with self.assertRaises(ValueError):
                release.prepare(root, txn, root / "outside.json", {})

    def test_concurrent_edit(self):
        """用途 确认准备后其他人更新配置时发布中止，不覆盖新内容。
        参数 无。
        返回值 无。
        """
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            txn = root / "txn"
            txn.mkdir()
            (root / "config").mkdir()
            path = root / "config" / "active.json"
            path.write_text('{"model":"old","vision_model":"old"}')
            release.prepare(root, txn, path, {})
            path.write_text('{"model":"other"}')
            with self.assertRaises(ValueError):
                release.switch(root, txn)
            release.restore(root, txn)
            self.assertEqual(json.loads(path.read_text())["model"], "other")

    def test_no_implicit_vision(self):
        """用途 保持显式关闭、仅文本及已经迁移的配置语义。
        参数 无。
        返回值 无。
        """
        for setting in ({}, {"vision_model": "off"}, {"include_images": False}):
            with self.subTest(setting=setting), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                txn = root / "txn"
                txn.mkdir()
                (root / "config").mkdir()
                path = root / "config" / "model.json"
                path.write_text(json.dumps(dict(setting, model="previous")))
                release.prepare(root, txn, path, {})
                release.switch(root, txn)
                self.assertEqual(json.loads(path.read_text()), dict(setting, model=release.MODEL))
                again = root / "again"
                again.mkdir()
                release.prepare(root, again, path, {})
                self.assertFalse((again / "next-model").exists())

    def test_smoke_rejects_wrong_release(self):
        """用途 保证手动验收仅限已部署版本且重复操作不消耗计费次数。
        参数 无。
        返回值 无。
        """
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sha = "a" * 40
            web = root / "web-releases" / (sha + ".123456")
            with patch.object(release, "service", return_value=(root, {}, None, web)):
                with self.assertRaises(ValueError):
                    release.smoke(root, "b" * 40)
                (root / (".filing-probe-" + sha)).touch()
                with self.assertRaises(FileExistsError):
                    release.smoke(root, sha)
