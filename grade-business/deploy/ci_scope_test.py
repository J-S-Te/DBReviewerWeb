"""用独立包图覆盖变更范围、测试分组和复用边界。"""
import unittest

import ci_scope as ci


class ScopeTest(unittest.TestCase):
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

    # 用途 验证各类变更只选择相应作业，未知目录和核心变更保留全量。
    # 参数 self 为范围测试实例。
    # 返回值 无，误跳测试或误触发发布时失败。
    def test_paths(self):
        for path, go, web, publish in (
            ("README.md", False, False, False),
            ("grade-business/web/src/App.vue", False, True, True),
            ("grade-business/deploy/github-test.sh", False, False, True),
            ("grade-business/web/src/views/ReportAiReview.vue", False, False, False),
            ("grade-business/migrations/114.sql", True, True, True),
            ("grade-business/internal/access/auth.go", True, True, True),
            ("grade-business/go.mod", True, True, True),
            ("unknown", True, True, True),
        ):
            with self.subTest(path=path):
                plan = ci.plan([path], GRAPH)
                self.assertEqual((bool(plan["matrix"]), plan["web"], plan["publish"]),
                                 (go, web, publish))
                if go:
                    self.assertEqual(plan["go_scope"], "full")

    # 用途 验证规则文件变动沿反向依赖传播，包括测试依赖，不扩大到无关业务。
    # 参数 self 为范围测试实例。
    # 返回值 无，漏包、重复包或不同范围错误复用会失败。
    def test_closure(self):
        path = "grade-business/internal/filingcontract/coverage.go"
        plan = ci.plan([path], GRAPH)
        self.assertCountEqual(packages(plan), [
            "internal/filingcontract", "internal/precheck", "internal/cases", "internal/cases",
            "cmd/manager", "cmd/manager",
        ])
        self.assertFalse(plan["web"])
        mixed = ci.plan([path, "grade-business/web/x.vue"], GRAPH)
        self.assertTrue(mixed["web"])
        self.assertNotEqual(plan["go_scope"], mixed["go_scope"])
        single = ci.plan(["grade-business/internal/precheck/x_test.go"], GRAPH)
        self.assertEqual(packages(single), ["internal/precheck"])
        self.assertTrue(single["matrix"][0]["reviewer"])
        self.assertTrue(single["matrix"][0]["tools"])

    # 用途 验证全量不漏新包、两组有序分配和宿主负责的测试边界。
    # 参数 self 为范围测试实例。
    # 返回值 无，分配或退回全量有误时失败。
    def test_full(self):
        full = ci.plan([], GRAPH)
        self.assertEqual(full["go_scope"], "full")
        self.assertEqual(len(full["matrix"]), 7)
        expected = [name for name in GRAPH if name != "internal/aireview"]
        self.assertCountEqual(packages(full), expected + ["cmd/manager", "internal/cases"])
        self.assertEqual(full, ci.plan(["grade-business/internal/deleted/x.go"], GRAPH))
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
}


# 用途 从实际执行清单中还原各分组待测试的包。
# 参数 plan 为待验证的作业计划。
# 返回值 包列表，按分片重复计入。
def packages(plan):
    return [pkg for job in plan["matrix"] for pkg in job["packages"].split()]


if __name__ == "__main__":
    unittest.main()
