"""按变更路径和 Go 包反向依赖生成平台 CI 计划。"""
import hashlib
import json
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
    "web/src/lib/reportAiReview.ts",
)
CORE = ("internal/access/", "internal/privacy/", "internal/httpx/", "internal/app/")
SHARDS = {"internal/cases": "cases", "cmd/manager": "manager"}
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
    if not set(SHARDS).issubset(result) or "internal/access" not in result:
        raise ValueError("平台基础包缺失")
    return result


# 用途 按历史耗时平衡两个普通包组，保留独立密码强度测试和大型包内分片。
# 参数 selected 是需要运行的平台包集合。
# 返回值 可传递给 Actions 的作业列表，每个普通包仅分配一次。
def matrix(selected):
    jobs = []
    if "internal/access" in selected:
        jobs.append(dict(name="access-pbkdf2", packages="internal/access", tools=False))
    for pkg, name in SHARDS.items():
        if pkg in selected:
            for shard in (1, 2):
                jobs.append(dict(name=f"{name}-{shard}/2", packages=pkg, shard=shard, tools=True))
    rest = selected.difference(SHARDS, {"internal/access"})
    seconds = {path.removeprefix("grade-business/"): cost for path, cost in TIMINGS["other"].items()}
    for n, group in enumerate(partition(rest, seconds, 2), 1):
        if group:
            jobs.append(dict(name=f"other-{n}/2", packages=" ".join(group),
                             tools=bool(TOOLS.intersection(group))))
    for item in jobs:
        item["reviewer"] = bool(REVIEWER.intersection(item["packages"].split()))
    return jobs


# 用途 计算代码变更的直接与间接使用方，纯测试变更仅影响所属包。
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
        elif path.startswith("deploy/") and not path.endswith((".sql", "/ci_scope.py")):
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
    if len(sys.argv) > 1:
        scope, shard = sys.argv[1:]
        candidates = (line.strip() for line in sys.stdin if line.strip())
        if scope != "manager" or shard not in ("1", "2"):
            raise SystemExit("测试分片参数无效")
        members = partition(candidates, TIMINGS[scope], 2)[int(shard) - 1]
        if not members:
            raise SystemExit("测试分片为空")
        print("\n".join(members))
        sys.exit(0)
    paths = sys.stdin.buffer.read().decode().rstrip("\0").split("\0")
    result = plan(paths, graph())
    print("reviewer=" + json.dumps(any(job["reviewer"] for job in result["matrix"])))
    print("go_scope=" + result["go_scope"])
    print("run_web=" + json.dumps(result["web"]))
    print("publish=" + json.dumps(result["publish"]))
    print("run_go=" + json.dumps(bool(result["matrix"])))
    print("matrix=" + json.dumps({"include": result["matrix"]}, separators=(",", ":")))
