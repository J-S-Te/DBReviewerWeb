"""按变更路径和 Go 包反向依赖生成平台 CI 计划。"""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from statistics import median

ROOT = Path(__file__).resolve().parents[1]
REPORT = (
    "internal/aireview/", "cmd/manager/report_review_serve", "cmd/report-review-edge/",
    "Dockerfile.report-review", "web/public/review/", "web/src/components/aireview/",
    "web/src/views/ReportAiReview.vue", "web/src/views/ReviewUpload.vue",
    "web/src/lib/reportAiReview.ts", "web/src/report-review/", "web/tests/reportReview",
)
CORE = ("internal/access/", "internal/privacy/", "internal/httpx/", "internal/app/")
MANAGER_SHARDS = 3
SPECIAL_PACKAGES = {"internal/access", "internal/cases", "cmd/manager"}
TIMINGS = json.loads(Path(__file__).with_name("go-test-timings.json").read_text(encoding="utf-8"))
REVIEWER = {"internal/precheck", "cmd/manager"}
TOOLS = REVIEWER | {"internal/wordtext", "internal/reportextract",
         "internal/publications", "internal/cases", "internal/reporthistory"}


def partition(candidates, seconds, total):
    """用途：按历史耗时均衡分配 Go 测试包或用例。
    参数：candidates 为本次 Go 枚举结果，seconds 为历史秒数，total 为分片数。
    返回值：每个分片的有序候选列表，每个候选只出现一次。
    """
    default_seconds = median(seconds.values()) if seconds else 1
    costs = {item: seconds.get(item, default_seconds) for item in candidates}
    groups = [[] for _ in range(total)]
    loads = [0] * total
    for item in sorted(costs, key=lambda name: (-costs[name], name)):
        shard = min(range(total), key=loads.__getitem__)
        groups[shard].append(item)
        loads[shard] += costs[item]
    return groups


# 用途 按事件确定比较范围，首次推送用分叉点覆盖分支上的全部提交。
# 参数 event 为事件名，ref 为完整引用，base 和 head 分别为事件基线和待测提交。
# 返回值 仓库相对路径列表。没有可靠基线或差异时返回空列表，交给全量测试。
def changed_paths(event, ref, base, head):
    if event not in ("push", "pull_request") or not re.fullmatch("[a-f0-9]{40}", head):
        return []
    try:
        if base == "0" * 40:
            if event != "push" or not ref.startswith("refs/heads/") or ref == "refs/heads/main":
                return []
            forks = subprocess.check_output([
                "git", "merge-base", "--all", "refs/remotes/origin/main", head,
            ]).splitlines()
            if len(forks) != 1:
                return []
            base = forks[0].decode("ascii")
        if not re.fullmatch("[a-f0-9]{40}", base):
            return []
        data = subprocess.check_output([
            "git", "diff", "--no-renames", "--name-only", "-z", base, head,
        ])
        return data.decode().rstrip("\0").split("\0") if data else []
    except (subprocess.CalledProcessError, UnicodeError):
        print("无法确定完整差异，保留全量测试。", file=sys.stderr)
        return []


# 用途 按历史耗时从当前 Go 枚举的测试列表中选取管理端分片。
# 参数 candidates 为本次全部可运行测试，shard 为从 1 开始的分片编号字符串。
# 返回值 选中的测试名称列表，编号无效或分片为空时报错。
def manager_tests(candidates, shard):
    if shard not in {str(i) for i in range(1, MANAGER_SHARDS + 1)}:
        raise ValueError("测试分片参数无效")
    group = partition(candidates, TIMINGS["manager"], MANAGER_SHARDS)[int(shard) - 1]
    if not group:
        raise ValueError("测试分片为空")
    return group


# 用途 读取 Linux 测试构建的包、直接依赖及包内外测试依赖。
# 参数 无，在平台模块目录运行，依赖解析异常时中止。
# 返回值 模块内包相对路径到依赖集合的映射。
def graph():
    template = '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}'
    raw = subprocess.check_output(
        ["go", "list", "-tags", "fasttest", "-f", template, "./..."], cwd=ROOT, text=True)
    result = {}
    for row in raw.splitlines():
        pkg, *deps = row.split()
        if not re.fullmatch(r"grade-business/[A-Za-z0-9_./-]+", pkg):
            raise ValueError("发现不支持的包路径")
        result[pkg.split("/", 1)[1]] = {dep.split("/", 1)[1] for dep in deps
                                       if dep.startswith("grade-business/")}
    if not SPECIAL_PACKAGES.issubset(result):
        raise ValueError("平台基础包缺失")
    return result


# 用途 办件包整包执行，管理端按耗时分片，独立保留真实密码强度测试。
# 参数 selected 是需要运行的平台包集合。
# 返回值 可传递给 Actions 的作业列表，每个普通包仅分配一次。
def matrix(selected):
    jobs = []
    if "internal/access" in selected:
        jobs.append(dict(name="access-pbkdf2", packages="internal/access", tools=False))
    if "internal/cases" in selected:
        jobs.append(dict(name="cases", packages="internal/cases", tools=True))
    if "cmd/manager" in selected:
        for shard in range(1, MANAGER_SHARDS + 1):
            jobs.append(dict(name=f"manager-{shard}/{MANAGER_SHARDS}", packages="cmd/manager",
                             shard=shard, tools=True))
    rest = selected - SPECIAL_PACKAGES
    seconds = {path.removeprefix("grade-business/"): cost for path, cost in TIMINGS["other"].items()}
    for n, group in enumerate(partition(rest, seconds, 2), 1):
        if group:
            jobs.append(dict(name=f"other-{n}/2", packages=" ".join(group),
                             tools=bool(TOOLS.intersection(group))))
    for item in jobs:
        item["reviewer"] = bool(REVIEWER.intersection(item["packages"].split()))
    return jobs


# 用途 根据变更和反向依赖选择作业，CI 本身、核心或未知变更走全量。
# 参数 files 为仓库相对路径，deps 为模块包依赖图。
# 返回值 测试范围标识、动态矩阵、前端验收和平台发布开关。
def plan(files, deps):
    changed, tests = set(), set()
    full = not files
    web = publish = False
    for file in files:
        if file.endswith(".md") or file.startswith("grade-business/docs/"):
            continue
        if file == ".github/workflows/report-review-test.yml":
            continue
        if not file.startswith("grade-business/"):
            full = True
            break
        path = file[len("grade-business/"):]
        if path.startswith(REPORT) or (path.startswith("deploy/") and "report-review" in path):
            continue
        publish = True
        if path.startswith("web/"):
            web = True
        elif path.startswith("deploy/") and not path.endswith((
            ".sql", "/ci_scope.py", "/ci-document-tools.sh", "/go-test-timings.json",
            "/ci-reviewer.sh",
        )):
            continue
        elif path.startswith(("cmd/", "internal/", "scripts/", "tests/")) and not path.startswith(CORE):
            pkg = path.rpartition("/")[0]
            if pkg not in deps:
                full = True
                break
            (tests if path.endswith("_test.go") else changed).add(pkg)
        else:
            full = True
            break
    if full:
        web = publish = True
        selected = set(deps)
    else:
        while True:
            users = {pkg for pkg, imports in deps.items() if changed & imports}
            if users <= changed:
                break
            changed.update(users)
        selected = changed | tests

    jobs = matrix({p for p in selected if p.split("/")[:2] != ["internal", "aireview"]})
    fingerprint = json.dumps([jobs, web], sort_keys=True).encode()
    scope = "full" if full else "plan-" + hashlib.sha256(fingerprint).hexdigest()
    return dict(go_scope=scope, matrix=jobs, web=web, publish=publish)


if __name__ == "__main__":
    if sys.argv[1:] == ["--git"]:
        paths = changed_paths(os.environ["EVENT_NAME"], os.environ["GITHUB_REF"],
                              os.environ["BASE_SHA"], os.environ["HEAD_SHA"])
    elif len(sys.argv) == 3 and sys.argv[1] == "manager":
        candidates = (line.strip() for line in sys.stdin if line.strip())
        print("\n".join(manager_tests(candidates, sys.argv[2])))
        sys.exit(0)
    elif len(sys.argv) == 1:
        paths = sys.stdin.buffer.read().decode().rstrip("\0").split("\0")
    else:
        raise SystemExit("测试范围参数无效")
    result = plan(paths, graph())
    print("tools=" + json.dumps(any(job["tools"] for job in result["matrix"])))
    print("reviewer=" + json.dumps(any(job["reviewer"] for job in result["matrix"])))
    print("go_scope=" + result["go_scope"])
    print("run_web=" + json.dumps(result["web"]))
    print("publish=" + json.dumps(result["publish"]))
    print("run_go=" + json.dumps(bool(result["matrix"])))
    print("matrix=" + json.dumps({"include": result["matrix"]}, separators=(",", ":")))
