"""只读核对两仓最新 main 及对应的实际执行结果。"""
import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.request

WEB = "J-S-Te/DBReviewerWeb"
REVIEW = "J-S-Te/DBFilingReviewer"


# 用途 只查询固定仓库的 GitHub API，禁止把平台凭据传给外部地址。
# 参数 repo 为固定仓库，path 为内部构造的查询路径。
# 返回值 解析后的响应，访问失败时中止发布。
def read_api(repo, path):
    headers = {"Accept": "application/vnd.github+json", "User-Agent": "filing-release"}
    if os.environ.get("GH_TOKEN"):
        headers["Authorization"] = "Bearer " + os.environ["GH_TOKEN"]
    request = urllib.request.Request(f"https://api.github.com/repos/{repo}/{path}", headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=15) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        # 平台令牌可能没有跨仓可见性，此时仅对公开审核仓做匿名只读查询。
        if repo != REVIEW or "Authorization" not in headers or error.code not in (403, 404):
            raise
    request.remove_header("Authorization")
    with urllib.request.urlopen(request, timeout=15) as response:
        return json.load(response)


# 用途 验证主线来源和实际作业，区分失败与主动跳过。
# 参数 repo 为固定仓库，run 为运行记录，workflow 为指定工作流，read 为查询函数。
# 返回值 实际作业状态字典，未成功时返回空字典。
def job_states(repo, run, workflow, read):
    if (run["head_repository"]["full_name"] != repo or run["head_branch"] != "main"
            or run["event"] != "push" or run["path"] != ".github/workflows/" + workflow
            or run["status"] != "completed" or run["conclusion"] != "success"):
        return {}
    jobs = read(repo, f"actions/runs/{int(run['id'])}/jobs?filter=latest&per_page=100")["jobs"]
    return {job["name"]: job["conclusion"] for job in jobs}


# 用途 平台主线只修改独立报告模块时，沿用最近一次实际部署的版本。
# 参数 head 是本次平台代码，read 读取平台推送和作业。
# 返回值 当前可用的平台提交，部署尚未完成或失败时返回 None。
def platform(head, read):
    path = "actions/workflows/ci-cd.yml/runs?branch=main&event=push&per_page=30"
    runs = read(WEB, path)["workflow_runs"]
    if not runs or runs[0]["head_sha"] != head:
        return None
    for run in runs:
        jobs = job_states(WEB, run, "ci-cd.yml", read)
        if jobs.get("image") == jobs.get("deploy") == "success":
            return run["head_sha"]
        if jobs.get("image") != "skipped" or jobs.get("deploy") != "skipped":
            break
    return None


# 用途 仅选择已部署的平台与已通过审核仓 CI 的最新引擎。
# 参数 web 是运行工作流的平台提交，reviewer 是锁定的引擎版本或空，read 为读取函数。
# 返回值 平台运行提交与审核提交的二元组，等待时返回 None。
def select(web, reviewer=None, read=read_api):
    if not re.fullmatch("[0-9a-f]{40}", web) or read(WEB, "commits/main")["sha"] != web:
        return None
    deployed = platform(web, read)
    if not deployed or not re.fullmatch("[0-9a-f]{40}", deployed):
        return None
    current = read(REVIEW, "commits/main")["sha"]
    if not re.fullmatch("[0-9a-f]{40}", current) or reviewer and reviewer != current:
        return None
    query = "actions/workflows/ci.yml/runs?branch=main&event=push&per_page=1"
    try:
        runs = read(REVIEW, query)["workflow_runs"]
    except urllib.error.HTTPError as error:
        # 平台可能先合入，此时审核仓主线尚未创建工作流。
        if error.code == 404:
            return None
        raise
    if not runs or runs[0]["head_sha"] != current:
        return None
    if job_states(REVIEW, runs[0], "ci.yml", read).get("verify") == "success":
        return deployed, current
    return None


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--expect")
    args = parser.parse_args()
    # 直接通知限定到原提交。平台发布后和定时补查仍可选择最新已通过的版本。
    requested = os.environ.get("REQUESTED_REVIEW_SHA")
    if requested and not re.fullmatch("[0-9a-f]{40}", requested):
        sys.exit("审核仓通知必须提供完整的 40 位小写提交 SHA")
    candidate = select(os.environ["GITHUB_SHA"], args.expect or requested or None)
    if args.expect:
        if candidate != (os.environ["PLATFORM_SHA"], args.expect):
            print("发布依据已变化，等待下一轮", file=sys.stderr)
            sys.exit(3)
    elif candidate:
        print("platform=" + candidate[0])
        print("sha=" + candidate[1])
    else:
        print("等待两仓当前主线实际完成测试和平台部署", file=sys.stderr)
