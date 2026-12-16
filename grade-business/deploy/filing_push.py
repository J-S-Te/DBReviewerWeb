"""只推送联测过的审核镜像，保留 Docker 真实回执，输出限于分层进度与耗时。"""

import errno
import fcntl
import os
import pty
import re
import select
import struct
import subprocess
import termios
import time

ANSI = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]")
LAYER = re.compile(r"([a-f0-9]{12}):\s+(Waiting|Preparing|Pushing|Pushed|Layer already exists|"
                   r"Mounted from|Retrying|Waiting for upload)(?:\s+(.*))?")
VOLUME = re.compile(r"\d+(?:\.\d+)?[kKMGT]?i?B(?:/\d+(?:\.\d+)?[kKMGT]?i?B)?")
TRANSIENT = re.compile(r"timeout|timed out|connection (?:reset|refused)|unexpected EOF|"
                       r"too many requests|\b(?:429|502|503|504)\b|temporary failure", re.I)


class Progress:
    # 用途 仅接收本次唯一标签的推送摘要，避免误用其他镜像回执。
    # 参数 self 为本次推送状态，tag 为经平台校验的完整候选引用。
    # 返回值 无。
    def __init__(self, tag):
        name = re.escape(tag.rsplit(":", 1)[1])
        self.receipt = re.compile(name + r": digest: (sha256:[a-f0-9]{64}) size: ([1-9][0-9]*)")
        self.matches = set()
        self.layers = {}
        self.transient = False
        self.denied = False
        self.start = self.changed = self.logged = time.monotonic()

    # 用途 识别终端刷新的分层进度，只用真实进度延长空闲时限。
    # 参数 self 为当前记录，line 为一行 Docker 输出，now 为单调时钟秒数。
    # 返回值 无，不转发仓库地址、原始错误正文和控制字符。
    def observe(self, line, now):
        line = ANSI.sub("", line).strip()
        if not line:
            return
        receipt = self.receipt.fullmatch(line)
        if receipt:
            self.matches.add(receipt.groups())
            return
        match = LAYER.fullmatch(line)
        if not match:
            self.denied |= bool(re.search("denied|unauthorized|authentication required|forbidden", line, re.I))
            self.transient |= bool(TRANSIENT.search(line))
            return
        layer, state, detail = match.groups()
        volume = VOLUME.search(detail or "") if state == "Pushing" else None
        value = state + (" " + volume[0] if volume else "")
        if self.layers.get(layer) == value:
            return
        if state in ("Waiting", "Preparing", "Retrying"):
            self.layers.setdefault(layer, state)
            return
        self.layers[layer] = value
        self.changed = now
        if not volume or now - self.logged >= 30:
            self.report(now)

    # 用途 定时标明累计耗时、最后进展以及各镜像层状态。
    # 参数 self 是进度记录，now 为当前单调时刻。
    # 返回值 无。
    def report(self, now):
        self.logged = now
        state = ", ".join(f"{key} {value}" for key, value in sorted(self.layers.items()))
        print(f"推送 {now-self.start:.0f}s，距上次进展 {now-self.changed:.0f}s，"
              f"{state or '等待 Docker 返回分层状态'}", flush=True)


# 用途 持续读取 Docker 的终端刷新，在无进展或达到总时限时停止本次尝试。
# 参数 fd 为终端读端，progress 为本次记录，idle 和 total 分别为静默与总时限秒数。
# 返回值 无，超时抛出 TimeoutError，其他读取错误向上传递。
def monitor(fd, progress, idle, total):
    pending = b""
    while True:
        now = time.monotonic()
        remaining = min(progress.changed + idle, progress.start + total) - now
        if remaining <= 0:
            progress.report(now)
            raise TimeoutError("审核镜像推送超时")
        if now - progress.logged >= 30:
            progress.report(now)
        if not select.select([fd], [], [], min(remaining, 2))[0]:
            continue
        try:
            chunk = os.read(fd, 32768)
        except OSError as exc:
            if exc.errno != errno.EIO:
                raise
            chunk = b""
        parts = re.split(rb"[\r\n]", pending + chunk)
        pending = parts.pop()[-8192:] if chunk else b""
        for line in parts:
            progress.observe(line.decode(errors="replace"), time.monotonic())
        if not chunk:
            return


# 用途 用伪终端获取分层上传进度，退出码和唯一摘要必须同时有效。
# 参数 command 为无凭据的参数列表，tag 是本次引用，idle 和 total 是两类时限秒数。
# 返回值 已验收的摘要和清单字节数，临时故障与永久错误分别报错。
def transfer(command, tag, idle=300, total=600):
    progress = Progress(tag)
    reader, writer = pty.openpty()
    try:
        fcntl.ioctl(writer, termios.TIOCSWINSZ, struct.pack("HHHH", 50, 180, 0, 0))
        with subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=writer, stderr=writer) as proc:
            os.close(writer)
            writer = None
            try:
                monitor(reader, progress, idle, total)
                code = proc.wait(timeout=5)
            finally:
                if proc.poll() is None:
                    proc.kill()
    finally:
        os.close(reader)
        if writer is not None:
            os.close(writer)
    if code:
        if progress.denied:
            raise ValueError("镜像仓库拒绝推送，请检查仓库权限")
        if progress.transient:
            raise ConnectionError("镜像仓库连接或限流错误")
        raise ValueError(f"Docker 推送退出码 {code}，未获得可信回执")
    if len(progress.matches) != 1:
        raise ValueError("审核镜像没有唯一且匹配本次标签的推送摘要")
    return progress.matches.pop()


# 用途 保证初次推送和重试都使用平台实际联测的本地镜像。
# 参数 tag 为本次专属标签，expected 为联测前记录的镜像 ID。
# 返回值 无，标签漂移、镜像丢失或查询失败则中止。
def verify_image(tag, expected):
    actual = subprocess.check_output(
        ["docker", "image", "inspect", "--format", "{{.Id}}", tag], text=True, timeout=15)
    if not re.fullmatch("sha256:[a-f0-9]{64}", expected) or actual.strip() != expected:
        raise ValueError("候选镜像与联测通过的镜像不一致")


# 用途 仅在网络临时故障或超时时对同一镜像再尝试一次。
# 参数 tag 为本次专属标签，image 为已联测的镜像 ID。
# 返回值 成功推送的唯一回执，第二次失败或不可恢复错误直接中止。
def publish(tag, image):
    verify_image(tag, image)
    try:
        return transfer(["docker", "push", tag], tag)
    except (TimeoutError, ConnectionError) as exc:
        print(f"{exc}，15 秒后重试同一镜像一次", flush=True)
    time.sleep(15)
    verify_image(tag, image)
    return transfer(["docker", "push", tag], tag)


if __name__ == "__main__":
    candidate = os.environ["TAG"]
    digest, size = publish(candidate, os.environ["TESTED_IMAGE"])
    # 保持历史回执查找所需的 Docker 摘要行，仅输出经过精确匹配的字段。
    print(f"{candidate.rsplit(':', 1)[1]}: digest: {digest} size: {size}")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        print(f"ref={os.environ['PULL']}@{digest}", file=output)
