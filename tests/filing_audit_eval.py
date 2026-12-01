"""使用脱敏标注和逐条审核记录计算备案缺陷召回及误报。"""

import argparse
import json
from collections import Counter
from pathlib import Path


KEY_FIELDS = ("ruleId", "subject", "field", "attachmentId", "location")


def case_index(data):
    """用途 按样本编号索引一份标注或结果并拒绝重复编号。
    参数 data 为带 cases 列表的输入对象。
    返回值 样本编号到样本记录的映射，格式不符时抛出 ValueError。
    """
    cases = {}
    for case in data["cases"]:
        identifier = case["id"]
        if not isinstance(identifier, str) or not identifier.strip() or identifier in cases:
            raise ValueError("样本编号必须非空且唯一")
        cases[identifier] = case
    return cases


def defect_key(record):
    """用途 用业务字段和规范化原件位置标识独立缺陷。
    参数 record 为脱敏后的标注或逐条结果，ZIP 成员使用 memberPath。
    返回值 缺陷唯一键，必填定位信息不完整时抛出 ValueError。
    """
    values = tuple(record.get(name) for name in KEY_FIELDS)
    if any(not isinstance(value, str) or not value.strip() for value in values):
        raise ValueError("每条缺陷需要规则、对象、字段、附件和原件位置")
    member = record.get("memberPath", "")
    if not isinstance(member, str):
        raise ValueError("归档成员路径必须是字符串")
    return (*values, member)


def stage_counts(labels, results, stage):
    """用途 按一个审核阶段统计独立缺陷并保留误报及漏判定位。
    参数 labels、results 为已索引的标注和结果，stage 为自动或最终阶段。
    返回值 缺陷级匹配明细、比例及样本覆盖情况。
    """
    matched, missed, false_positives, missing_cases = [], [], [], []
    clean_cases, false_positive_cases, duplicates, pending = 0, 0, 0, 0
    for case_id, gold in labels.items():
        result = results.get(case_id, {})
        if stage not in result:
            missing_cases.append(case_id)
        candidates = Counter()
        for record in result.get(stage, []):
            status = record["status"]
            if status == "confirmed":
                candidates[defect_key(record)] += 1
            elif status == "pending":
                pending += 1
            elif status != "dismissed":
                raise ValueError("结果状态必须是 confirmed、pending 或 dismissed")
        duplicates += sum(count - 1 for count in candidates.values())
        reported = set(candidates)
        matched.extend(case_details(case_id, gold & reported))
        missed.extend(case_details(case_id, gold - reported))
        false_positives.extend(case_details(case_id, reported - gold))
        if not gold:
            clean_cases += 1
            false_positive_cases += bool(reported)
    return {
        "matched": len(matched), "missed": len(missed), "falsePositives": len(false_positives),
        "recall": ratio(len(matched), len(matched) + len(missed)),
        "precision": ratio(len(matched), len(matched) + len(false_positives)),
        "cleanCaseFalsePositiveRate": ratio(false_positive_cases, clean_cases),
        "duplicates": duplicates, "pending": pending, "missingCases": sorted(missing_cases),
        "missedDetails": missed, "falsePositiveDetails": false_positives,
        "byRule": counts_by_rule(matched, missed, false_positives),
    }


def ratio(numerator, denominator):
    """用途 计算可观测比例，样本为空时保持未知。
    参数 numerator 和 denominator 分别为计数和样本规模。
    返回值 比例或 None。
    """
    return numerator / denominator if denominator else None


def case_details(case_id, keys):
    """用途 将缺陷键转成可追溯的明细。
    参数 case_id 为样本编号，keys 为独立缺陷键集合。
    返回值 按缺陷键排序的明细列表。
    """
    return [{"caseId": case_id, **dict(zip((*KEY_FIELDS, "memberPath"), key))}
            for key in sorted(keys)]


def counts_by_rule(matched, missed, false_positives):
    """用途 汇总各规则的命中、漏判和误报。
    参数 matched、missed、false_positives 为三类逐条明细。
    返回值 按审核规则编号组织的计数。
    """
    groups = {"matched": matched, "missed": missed, "falsePositives": false_positives}
    counts = {name: Counter(item["ruleId"] for item in items) for name, items in groups.items()}
    rules = set().union(*counts.values())
    return {rule: {name: tally[rule] for name, tally in counts.items()} for rule in sorted(rules)}


def evaluate(gold, observed):
    """用途 对同一份标注分别计算自动预审与最终复核的业绩。
    参数 gold 为标注集，observed 为逐样本结果，可带脱敏的版本元数据。
    返回值 两阶段评测结果，无最终记录时端到端结果为 None。
    """
    labels = {}
    for case_id, case in case_index(gold).items():
        keys = [defect_key(record) for record in case["defects"]]
        if len(set(keys)) != len(keys):
            raise ValueError("标注集中同一缺陷必须只出现一次")
        labels[case_id] = set(keys)
    results = case_index(observed)
    if results.keys() - labels.keys():
        raise ValueError("结果集含未标注样本")
    final = None
    if any("final" in case for case in results.values()):
        final = stage_counts(labels, results, "final")
    return {"cases": len(labels), "goldDefects": sum(map(len, labels.values())),
            "automated": stage_counts(labels, results, "automated"), "endToEnd": final,
            "metadata": observed.get("metadata", {})}


def main():
    """用途 从本地 JSON 文件读取脱敏评测材料并输出 JSON 报告。
    参数 无，文件路径由命令行指定。
    返回值 无，输入不合法时以非零状态退出。
    """
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("gold", type=Path)
    parser.add_argument("observed", type=Path)
    arguments = parser.parse_args()
    try:
        gold, observed = (json.loads(path.read_text(encoding="utf-8"))
                          for path in (arguments.gold, arguments.observed))
        report = evaluate(gold, observed)
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.error(str(error))
    print(json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
