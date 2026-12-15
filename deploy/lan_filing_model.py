"""在内网发布锁内迁移官方模型配置，单独按部署版本执行手动验收。"""

import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from urllib.parse import urlsplit


EXAMPLE = Path(__file__).resolve().parents[1] / "config/filing-audit.deepseek.example.json"
MODEL = json.loads(EXAMPLE.read_text(encoding="utf-8"))["model"]
CONFIG = "GRADE_BUSINESS_FILING_AI_CONFIG"
VISION = "DEEPSEEK_VISION_MODEL"
MODEL_ENV = {CONFIG, VISION, "DEEPSEEK_BASE_URL", "DEEPSEEK_API_KEY",
             "REVIEW_TEXT_API_KEY", "REVIEW_VISION_API_KEY"}


def service(root):
    """用途 读取当前服务的模型专用环境和工作目录，禁止混用其他进程的配置。
    参数 root 为部署根目录。
    返回值 进程目录、模型环境、配置路径和前端版本目录，身份不符时报错。
    """
    pid = subprocess.check_output(
        ["systemctl", "show", "grade-business.service", "-p", "MainPID", "--value"],
        text=True).strip()
    proc = Path("/proc") / str(int(pid))
    if not (proc / "exe").samefile(root / "grade-business"):
        raise ValueError("运行程序与当前发布不符")
    env = {}
    web = ""
    for pair in (proc / "environ").read_bytes().split(b"\0"):
        key, _, value = os.fsdecode(pair).partition("=")
        if key in MODEL_ENV:
            env[key] = value
        elif key == "GRADE_BUSINESS_WEB_DIR":
            web = value
    filename = env.get(CONFIG, "").strip() or "config/filing-audit.deepseek.local.json"
    return proc, env, (proc / "cwd").resolve() / filename, Path(web)


def prepare(root, txn, path, env):
    """用途 在私有事务目录准备官方单通道配置、原件备份及必要的环境变量覆盖。
    参数 root 为部署根目录，txn 为事务目录，path 为生效配置，env 为模型环境。
    返回值 无，非官方配置跳过，路径或备份不安全时失败。
    """
    base = env.get("DEEPSEEK_BASE_URL", "").strip()
    if base:
        url = urlsplit(base)
        if url.scheme != "https" or url.hostname != "api.deepseek.com" or url.port not in (None, 443):
            return
    if path.is_symlink() or path.suffix != ".json" or path.parent.resolve() != root.resolve() / "config":
        raise ValueError("模型配置不在受管目录")
    if not path.exists():
        return
    cfg = json.loads(path.read_text(encoding="utf-8"))
    if "text" in cfg or "vision" in cfg:
        return
    vision = env.get(VISION, "").strip()
    enabled = cfg.get("include_images", True) and (vision or cfg.get("vision_model", "")).lower() != "off"
    changed = dict(cfg, model=MODEL)
    if enabled and (vision or cfg.get("vision_model")):
        changed["vision_model"] = MODEL
    if vision and enabled:
        (txn / "vision.env").write_text(f"{VISION}={MODEL}\n", encoding="utf-8")
    if changed == cfg:
        return
    backup = txn / "previous-model"
    fresh = txn / "next-model"
    info = path.stat()
    shutil.copy2(path, backup)
    if json.loads(backup.read_bytes()) != cfg or backup.read_bytes() != path.read_bytes():
        raise ValueError("模型配置备份与原件不一致")
    shutil.copy2(backup, fresh)
    fresh.write_text(json.dumps(changed, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    if json.loads(fresh.read_bytes()) != changed or fresh.stat().st_size > 65536:
        raise ValueError("新模型配置不完整")
    for file in (fresh, backup):
        os.chown(file, info.st_uid, info.st_gid)
    (txn / "model-name").write_text(path.name, encoding="utf-8")
    print(f"已备份并校验备案审核配置，目标文本模型 {MODEL}，视觉模型同步 {changed.get('vision_model') == MODEL}")


def switch(root, txn):
    """用途 原子切换配置，拒绝覆盖准备期间产生的外部修改。
    参数 root 为部署根目录，txn 为同文件系统的私有发布事务目录。
    返回值 无，未准备变更时跳过，检测到并发修改时失败。
    """
    fresh = txn / "next-model"
    if not fresh.is_file():
        return
    path = root / "config" / (txn / "model-name").read_text()
    if path.is_symlink() or path.read_bytes() != (txn / "previous-model").read_bytes():
        raise ValueError("发布期间模型配置已变更")
    fresh.replace(path)


def restore(root, txn):
    """用途 只在新配置已切换时恢复上版配置和权限。
    参数 root 为部署根目录，txn 为已有回退备份的事务目录。
    返回值 无，恢复失败时报错供外层保留备份。
    """
    backup = txn / "previous-model"
    if backup.exists() and (txn / "model-name").exists() and not (txn / "next-model").exists():
        path = root / "config" / (txn / "model-name").read_text()
        backup.replace(path)


def smoke(root, revision):
    """用途 对锁定发布版本的在线程序执行一次合成验收，不转交业务库配置。
    参数 root 为部署根目录，revision 为操作员确认的完整提交号。
    返回值 无，重复调用、版本不符或任一模型未通过时失败。
    """
    proc, env, _, web = service(root)
    if (not re.fullmatch("[0-9a-f]{40}", revision) or web.parent != root / "web-releases"
            or not web.name.startswith(revision + ".")):
        raise ValueError("部署版本不符")
    identity = proc.stat()
    marker = root / (".filing-probe-" + revision)
    marker.touch(mode=0o600, exist_ok=False)
    print(f"核对在运行的服务版本 {revision}，手动验收合成文本与图像", flush=True)
    os.chdir(proc / "cwd")
    os.setgroups([])
    os.setgid(identity.st_gid)
    os.setuid(identity.st_uid)
    os.execve(root / "grade-business", ["grade-business", "filing-model-smoke"], env)


if __name__ == "__main__":
    action, folder, arg = sys.argv[1:]
    root = Path(folder)
    txn = Path(arg)
    try:
        if action == "prepare":
            _, env, path, _ = service(root)
            prepare(root, txn, path, env)
        elif action == "switch":
            switch(root, txn)
        elif action == "restore":
            restore(root, txn)
        elif action == "smoke":
            smoke(root, arg)
        else:
            raise ValueError("未知操作")
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        sys.exit(f"模型配置操作 {action} 失败 ({type(error).__name__})，请检查部署版本、配置及授权。")
