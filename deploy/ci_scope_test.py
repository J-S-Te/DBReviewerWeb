"""用独立包图覆盖变更范围、测试分组和复用边界。"""
import subprocess
import unittest
from unittest.mock import patch

import ci_scope as ci


class ScopeTest(unittest.TestCase):
    # 用途 验证审核入口及其回归测试可以单独发布。
    # 参数 self 为测试实例。
    # 返回值 无，独立改动触发平台发布或混合改动漏发时失败。
    def test_independent_report_web(self):
        files = ["web/src/report-review/main.ts",
                 "web/tests/reportReviewIndependent.test.mjs"]
        self.assertFalse(ci.plan(files, GRAPH)["publish"])
        self.assertTrue(ci.plan(files + ["web/src/App.vue"], GRAPH)["publish"])

    def test_places_long_tests_in_different_shards(self):
        """用途：验证重用例分开调度，所有候选（含无历史耗时项）恰好执行一次。
        参数 self 为单测上下文。
        返回值：无。
        """
        candidates = ["LongA", "ShortA", "LongB", "ShortB", "New"]
        seconds = {"LongA": 12, "LongB": 10, "ShortA": 1, "ShortB": 2}
        groups = ci.partition(candidates, seconds, 2)

        self.assertCountEqual([item for group in groups for item in group], candidates)
        self.assertFalse(any({"LongA", "LongB"} <= set(group) for group in groups))
        self.assertEqual(groups, ci.partition(reversed(candidates), seconds, 2))

    # 用途 验证新分支首次推送对比唯一分叉点，保留所有提交和删除路径。
    # 参数 self 为测试实例。
    # 返回值 无，未使用分叉点或遗漏变动时失败。
    def test_first_push(self):
        head, fork = "a" * 40, "b" * 40
        paths = ["deploy/github-test.sh", "旧文件.md"]
        raw = ("\0".join(paths) + "\0").encode()
        with patch("ci_scope.subprocess.check_output", side_effect=[fork.encode()+b"\n", raw]) as git:
            actual = ci.changed_paths("push", "refs/heads/feature", "0" * 40, head)
        self.assertEqual(actual, paths)
        self.assertEqual(git.call_args_list[0].args[0],
                         ["git", "merge-base", "--all", "refs/remotes/origin/main", head])
        self.assertEqual(git.call_args_list[1].args[0],
                         ["git", "diff", "--no-renames", "--name-only", "-z", fork, head])
        plan = ci.plan(actual, GRAPH)
        self.assertTrue(plan["publish"])
        self.assertFalse(plan["matrix"])

    # 用途 检查主线、计划任务、无分叉点、多分叉点和 Git 异常均保留全量。
    # 参数 self 为测试实例。
    # 返回值 无，范围不确定却跳过测试时失败。
    def test_full_on_uncertainty(self):
        head, zero, fork = "a" * 40, "0" * 40, b"b" * 40
        for event, ref in [("push", "refs/heads/main"), ("push", ""),
                           ("pull_request", "refs/pull/2/merge"), ("schedule", "refs/heads/main"),
                           ("workflow_dispatch", "refs/heads/main")]:
            with self.subTest(event=event, ref=ref), patch("ci_scope.subprocess.check_output") as git:
                self.assertEqual(ci.changed_paths(event, ref, zero, head), [])
                git.assert_not_called()
        for result in [[b""], [fork + b"\n" + b"c" * 40], [fork, b""],
                       [subprocess.CalledProcessError(1, "git")],
                       [fork, subprocess.CalledProcessError(1, "git")]]:
            with patch("ci_scope.subprocess.check_output", side_effect=result):
                paths = ci.changed_paths("push", "refs/heads/feature", zero, head)
                self.assertEqual(ci.plan(paths, GRAPH)["go_scope"], "full")

    # 用途 验证普通推送和 PR 仍使用各自的事件基线。
    # 参数 self 为测试实例。
    # 返回值 无，复用错误基线或遗漏核心变动时失败。
    def test_existing_base(self):
        head, base = "a" * 40, "b" * 40
        for event in ("push", "pull_request"):
            raw = b"migrations/114.sql\0"
            with patch("ci_scope.subprocess.check_output", return_value=raw) as git:
                paths = ci.changed_paths(event, "refs/heads/test", base, head)
            self.assertEqual(git.call_count, 1)
            self.assertEqual(git.call_args.args[0][-2:], [base, head])
            self.assertEqual(ci.plan(paths, GRAPH)["go_scope"], "full")

    def test_manager_and_cases(self):
        """用途：验证管理端和办件包各自整包执行，访问控制单独运行。
        参数：self 为测试实例。
        返回值：无，缺包、重复、错误分片或联测依赖不正确时失败。
        """
        jobs = ci.matrix({"internal/access", "internal/cases", "cmd/manager"})
        self.assertEqual(jobs, [
            dict(name="access-pbkdf2", packages="internal/access", tools=False, reviewer=False),
            dict(name="cases", packages="internal/cases", tools=True, reviewer=False),
            dict(name="manager", packages="cmd/manager", tools=True, reviewer=True),
        ])

    # 用途 验证各类变更只选择相应作业，未知目录和核心变更保留全量。
    # 参数 self 为范围测试实例。
    # 返回值 无，误跳测试或误触发发布时失败。
    def test_paths(self):
        for path, go, web, publish in (
            ("design/previews/admin/列表.png", False, False, False),
            ("design/prototypes/login/index.html", False, False, False),
            ("docs/archive/verification.log", False, False, False),
            ("cmd/report-review-edge/main.go", False, False, False),
            ("internal/aireview/runner.go", False, False, False),
            ("deploy/report-review-test.sh", False, False, False),
            ("Dockerfile.report-review", False, False, False),
            ("Dockerfile", True, True, True),
            (".dockerignore", True, True, True),
            ("README.md", False, False, False),
            ("web/src/App.vue", False, True, True),
            ("deploy/github-test.sh", False, False, True),
            ("web/src/views/ReportAiReview.vue", False, False, False),
            ("migrations/114.sql", True, True, True),
            ("internal/access/auth.go", True, True, True),
            ("deploy/ci-document-tools.sh", True, True, True),
            ("deploy/go-test-timings.json", True, True, True),
            ("go.mod", True, True, True),
            ("unknown", True, True, True),
        ):
            with self.subTest(path=path):
                plan = ci.plan([path], GRAPH)
                self.assertEqual((bool(plan["matrix"]), plan["web"], plan["publish"]),
                                 (go, web, publish))
                if go:
                    self.assertEqual(plan["go_scope"], "full")

    def test_filing_templates(self):
        """用途：模板变更必须校验两种 Word 格式，且不单独发布平台。
        参数：self 为测试实例。
        返回值：无，漏测模板或混合变更丢失平台检查时失败。
        """
        files = ["templates/filing/备案表.doc", "templates/filing/定级报告.docx"]
        for extra in ([], ["web/src/App.vue"]):
            plan = ci.plan(files + extra, GRAPH)
            self.assertCountEqual(packages(plan), ["internal/cases", "internal/wordtext"])
            self.assertTrue(all(job["tools"] for job in plan["matrix"]))
            self.assertEqual(plan["web"], bool(extra))
            self.assertEqual(plan["publish"], bool(extra))

    def test_closure(self):
        """用途：验证规则文件变更沿反向依赖传播，包含测试依赖。
        参数：self 为测试实例。
        返回值：无，缺包、重复执行或跨范围复用时失败。
        """
        path = "internal/filingcontract/coverage.go"
        plan = ci.plan([path], GRAPH)
        self.assertCountEqual(packages(plan), [
            "internal/filingcontract", "internal/precheck", "internal/cases",
            "cmd/manager",
        ])
        self.assertFalse(plan["web"])
        mixed = ci.plan([path, "web/x.vue"], GRAPH)
        self.assertTrue(mixed["web"])
        self.assertNotEqual(plan["go_scope"], mixed["go_scope"])
        single = ci.plan(["internal/precheck/x_test.go"], GRAPH)
        self.assertEqual(packages(single), ["internal/precheck"])
        self.assertTrue(single["matrix"][0]["reviewer"])
        self.assertTrue(single["matrix"][0]["tools"])

    def test_full(self):
        """用途：验证全量计划覆盖每个平台包一次并保持稳定分组。
        参数：self 为测试实例。
        返回值：无，包选择、分组或全量回退错误时失败。
        """
        full = ci.plan([], GRAPH)
        self.assertEqual(full["go_scope"], "full")
        self.assertEqual(len(full["matrix"]), 5)
        expected = [name for name in GRAPH if name != "internal/aireview"]
        self.assertCountEqual(packages(full), expected)
        self.assertEqual(full, ci.plan(["internal/deleted/x.go"], GRAPH))
        self.assertEqual(full, ci.plan([], dict(reversed(list(GRAPH.items())))))
        for item in full["matrix"]:
            selected = set(item["packages"].split())
            self.assertEqual(item.get("reviewer", False),
                             bool(selected & {"internal/precheck", "cmd/manager"}))
            if "internal/implementations" in item["packages"]:
                self.assertNotIn("internal/precheck", item["packages"])


GRAPH = {
    "internal/access": set(),
    "internal/filingcontract": set(),
    "internal/precheck": {"internal/filingcontract"},
    "internal/cases": {"internal/precheck"},
    "internal/aireview": {"internal/cases"},
    "cmd/manager": {"internal/cases"},
    "internal/implementations": set(),
    "internal/new": set(),
    "internal/wordtext": set(),
}


def packages(plan):
    """用途：从作业计划还原待测包清单，保留重复项供断言检查。
    参数：plan 为待验证的作业计划。
    返回值：按执行次序排列的包名。
    """
    return [pkg for job in plan["matrix"] for pkg in job["packages"].split()]


if __name__ == "__main__":
    unittest.main()
