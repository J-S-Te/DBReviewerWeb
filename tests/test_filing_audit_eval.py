import unittest

from filing_audit_eval import evaluate


def defect(location, field="credit", subject="系统甲", status="confirmed"):
    """用途 构造无需敏感数据的缺陷或候选。
    参数 location、field、subject、status 分别为定位、字段、对象和结论。
    返回值 评测输入中的逐条记录。
    """
    return {"ruleId": "system_and_unit", "subject": subject, "field": field,
            "attachmentId": "fixture", "location": location, "status": status}


class FilingAuditEvaluationTest(unittest.TestCase):
    def test_duplicates_and_pending_do_not_inflate_recall(self):
        """用途 验证重复报告去重且条件待核实不计命中。
        参数 无。
        返回值 无。
        """
        first = defect("第 1 段")
        second = defect("第 2 段")
        report = evaluate({"cases": [{"id": "A", "defects": [first, second]}]}, {"cases": [
            {"id": "A", "automated": [first, first, defect("第 2 段", status="pending")],
             "final": [first, second]},
        ]})
        self.assertEqual(report["automated"]["matched"], 1)
        self.assertEqual(report["automated"]["missed"], 1)
        self.assertEqual(report["automated"]["duplicates"], 1)
        self.assertEqual(report["automated"]["pending"], 1)
        self.assertEqual(report["endToEnd"]["recall"], 1.0)

    def test_failed_and_clean_cases_stay_in_denominators(self):
        """用途 验证失败任务保留漏判且无缺陷备案件计入误报统计。
        参数 无。
        返回值 无。
        """
        report = evaluate({"cases": [{"id": "A", "defects": [defect("第 1 段")]},
                                     {"id": "B", "defects": []}]},
                          {"cases": [{"id": "B", "automated": [defect("第 2 段")]}]})
        self.assertEqual(report["automated"]["recall"], 0.0)
        self.assertEqual(report["automated"]["cleanCaseFalsePositiveRate"], 1.0)
        self.assertEqual(report["automated"]["falsePositives"], 1)
        self.assertEqual(report["automated"]["missingCases"], ["A"])
        self.assertIsNone(report["endToEnd"])

    def test_missing_final_case_keeps_its_defects_in_denominator(self):
        """用途 验证开始端到端计分后保留未完成复核的漏判。
        参数 无。
        返回值 无。
        """
        first = defect("第 1 段")
        second = defect("第 2 段")
        report = evaluate({"cases": [{"id": "A", "defects": [first]},
                                     {"id": "B", "defects": [second]}]},
                          {"cases": [{"id": "A", "final": [first]}]})
        self.assertEqual(report["endToEnd"]["recall"], 0.5)
        self.assertEqual(report["endToEnd"]["missingCases"], ["B"])
