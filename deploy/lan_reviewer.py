"""在内网发布锁内用平台自己的客户端校验独立审核服务，不读取或改写模型配置。"""

import os
from pathlib import Path
import re
import stat
import subprocess
import sys


REQUIRED = {"REVIEW_SERVICE_URL", "REVIEW_SERVICE_TOKEN"}
MODEL_ENV = {
    "GRADE_BUSINESS_FILING_AI_CONFIG", "REVIEW_MODEL_CONFIG",
    "DEEPSEEK_API_KEY", "DEEPSEEK_BASE_URL", "DEEPSEEK_VISION_MODEL",
    "REVIEW_TEXT_API_KEY", "REVIEW_VISION_API_KEY",
}


def settings(path):
    """用途 读取发布账户独占的服务配置，禁止执行脚本和混入额外环境变量。
    参数 path 是供 systemd 加载的同一份 reviewer.env。
    返回值 仅含平台服务地址及凭据的映射，拒绝符号链接、权限错误和重复字段。
    """
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(fd)
        if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid()
                or info.st_mode & 0o077 or info.st_size > 16384):
            raise ValueError("请使用发布账户独占的服务配置")
        lines = stream.read(16385).decode("ascii").splitlines()
    values = {}
    for line in lines:
        if not line or line.startswith("#"):
            continue
        key, _, value = line.partition("=")
        if (key not in REQUIRED or key in values or not value
                or re.search(r"""[\s'"\\]""", value)):
            raise ValueError("请使用未加引号的独立服务配置")
        values[key] = value
    if values.keys() != REQUIRED or len(values["REVIEW_SERVICE_TOKEN"]) < 32:
        raise ValueError("平台未配置有效的审核服务地址与密钥")
    return values


def service_environment(root):
    """用途 核对实际运行程序归属，只读取与本次接入核查有关的环境字段。
    参数 root 为内网平台发布目录。
    返回值 已运行平台进程的服务接入信息及前端版本目录，进程与二进制不符时失败。
    """
    pid = subprocess.check_output(
        ["systemctl", "show", "grade-business.service", "-p", "MainPID", "--value"],
        text=True, timeout=5).strip()
    proc = Path("/proc") / str(int(pid))
    if not (proc / "exe").samefile(root / "grade-business"):
        raise ValueError("运行程序与当前发布不符")
    values = {}
    for pair in (proc / "environ").read_bytes().split(b"\0"):
        key, _, value = os.fsdecode(pair).partition("=")
        if key in REQUIRED or key in MODEL_ENV or key == "GRADE_BUSINESS_WEB_DIR":
            values[key] = value
    return values


def probe(binary, values):
    """用途 用正式服务客户端检查非计费能力接口，避免把密钥放进命令行和日志。
    参数 binary 为受信平台构建产物，values 是仅含服务地址和凭据的环境。
    返回值 无，超时、版本或能力校验失败时抛出异常。
    """
    subprocess.run([binary, "filing-reviewer-ready"], env=values, check=True, timeout=20,
                   stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def verify(root, revision, values):
    """用途 确认运行中的平台确实使用本次授权的审核服务，且没有遗留模型变量。
    参数 root 为平台发布目录，revision 为平台提交标识，values 为预期服务配置。
    返回值 无，版本、凭据、进程隔离或服务探针失败时抛出异常。
    """
    active = service_environment(root)
    web = Path(active.get("GRADE_BUSINESS_WEB_DIR", ""))
    if (not re.fullmatch("[0-9a-f]{40}", revision) or web.parent != root / "web-releases"
            or not web.name.startswith(revision + ".")):
        raise ValueError("平台部署版本不符")
    if MODEL_ENV.intersection(active) or any(active.get(k) != v for k, v in values.items()):
        raise ValueError("平台进程未应用独立服务配置")
    probe(root / "grade-business", values)


if __name__ == "__main__":
    action, folder, arg = sys.argv[1:]
    root = Path(folder)
    try:
        config = settings(root / "reviewer.env")
        if action == "check":
            probe(Path(arg).resolve(strict=True), config)
        elif action == "verify":
            verify(root, arg, config)
        else:
            raise ValueError("未知操作")
        print("平台已通过独立备案审核服务接入检查，本次没有调用模型。")
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        sys.exit(f"备案审核服务检查失败（{type(exc).__name__}），请核对 reviewer.env、版本及服务能力。")
