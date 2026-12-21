"""GitHub test 发布和平台回滚共用的 ACR 仓库及标签规则。"""

import argparse
import os
import re

REVIEWER_PREFIX = "filing-reviewer-"
REPORT_REVIEW_PREFIX = "report-review-"
TAG = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}")
CI_TAG = re.compile(r"[0-9a-f]{40}-[1-9][0-9]*-[1-9][0-9]*")
ACR_HOST = re.compile(r"([a-z0-9][a-z0-9-]*-registry)\.(cn-[a-z0-9-]+)\.cr\.aliyuncs\.com")
REPO_PATH = re.compile(r"[a-z0-9][a-z0-9_.-]{0,127}/[a-z0-9][a-z0-9_.-]{0,127}")


class CatalogError(Exception):
    """镜像引用或目录查询可安全报告的失败。"""


# 用途 校验公网 ACR 和对应 VPC 地址，得到公开入口、仓库名和认证区域。
# 参数 public_repository、pull_repository 为平台已核实的两种仓库引用。
# 返回值 公网 HTTPS 根地址、仓库名称和区域；输入越界时抛错。
def registry_location(public_repository, pull_repository):
    host, sep, repo = public_repository.partition("/")
    match = ACR_HOST.fullmatch(host)
    if not (match and sep and REPO_PATH.fullmatch(repo)):
        raise CatalogError("镜像目录查询的仓库地址无效。")
    instance, region = match.groups()
    if pull_repository != f"{instance}-vpc.{region}.cr.aliyuncs.com/{repo}":
        raise CatalogError("公网和 VPC 镜像仓库不一致。")
    return f"https://{host}", repo, region


# 用途 为平台和审核镜像生成互斥的推送标签和同仓库的拉取地址。
# 参数 service 标识待发布的服务，env 提供共享仓库配置、提交和运行标识。
# 返回值 带标签的公网推送引用和不含标签的 VPC 仓库，配置错误时抛错。
def image_refs(service, env):
    repo = env["ACR_NAMESPACE"] + "/" + env["ACR_REPOSITORY"]
    push = env["ACR_PUSH_REGISTRY"] + "/" + repo
    pull = env["ACR_PULL_REGISTRY"] + "/" + repo
    registry_location(push, pull)

    if service == "platform":
        sha, prefix = env["GITHUB_SHA"], ""
    elif service == "report-review":
        sha, prefix = env["GITHUB_SHA"], REPORT_REVIEW_PREFIX
    elif service == "reviewer":
        sha, prefix = env["REVIEW_SHA"], REVIEWER_PREFIX
    else:
        raise CatalogError("未知发布服务。")
    tag = f"{sha}-{env['GITHUB_RUN_ID']}-{env['GITHUB_RUN_ATTEMPT']}"
    if not CI_TAG.fullmatch(tag) or not TAG.fullmatch(prefix + tag):
        raise CatalogError("提交、运行编号或重试次数无效。")
    return f"{push}:{prefix}{tag}", pull


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("service", choices=("platform", "reviewer", "report-review"))
    try:
        push_tag, pull_image = image_refs(parser.parse_args().service, os.environ)
    except (KeyError, CatalogError) as error:
        raise SystemExit(f"生成 ACR 引用失败，检查配置 {error}") from error
    print(f"push_tag={push_tag}")
    print(f"pull_image={pull_image}")
