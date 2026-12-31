"""在独立审核测试服切换两个已预置的回环 OCR 通道。仅部署管理员在主机执行。"""
import argparse
import fcntl
import http.client
import json
import os
from pathlib import Path
import select
import subprocess
import sys
import tempfile
import time

ROOT = Path("/opt/db-assessment-filing-and-supervision-system")
ROUTE = ROOT / "v2-runtime/config/paddle.json"
APP = "db-assessment-report-review-test-review-1"
DB = "db-assessment-filing-and-supervision-system-test-postgres-1"
PORTS = (18596, 18597)
ACTIVE = ("SELECT count(*) FROM report_ai_review_runs WHERE status IN "
          "('QUEUED','PARSING','REVIEWING','VALIDATING');")


def query(session, sql):
    session.stdin.write(sql + "\n")
    session.stdin.flush()
    if not select.select([session.stdout], [], [], 10)[0]:
        raise TimeoutError("数据库锁连接无响应")
    result = session.stdout.readline().strip()
    if not result:
        raise RuntimeError("数据库锁连接断开")
    return result


def drain(session, deadline):
    # 第一把锁阻止新任务入队，第二把与既有发布脚本、旧版准入互斥。
    for key in (271123890, 271123889):
        if query(session, f"SELECT pg_try_advisory_lock({key});") != "t":
            raise RuntimeError("审核服务正在发布或接收任务，请稍后再试")
    while time.monotonic() < deadline:
        if int(query(session, ACTIVE)) == 0:
            return
        time.sleep(3)
    raise TimeoutError("仍有任务未结束，保留旧通道")


def check_gpu(port, cfg):
    path = ROUTE.parent / cfg["token_file"]
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
    try:
        conn.request("GET", "/health", headers={"Authorization": "Bearer " + path.read_text().strip()})
        response = conn.getresponse()
        body = response.read(65537)
        if response.status != 200 or len(body) > 65536 or json.loads(body).get("status") != "READY":
            raise RuntimeError("OCR 未就绪")
    finally:
        conn.close()


def replace_config(data):
    info = ROUTE.stat()
    with tempfile.NamedTemporaryFile(dir=ROUTE.parent, delete=False) as f:
        try:
            f.write(data)
            f.flush()
            os.fchown(f.fileno(), info.st_uid, info.st_gid)
            os.fchmod(f.fileno(), info.st_mode & 0o777)
            os.fsync(f.fileno())
            os.replace(f.name, ROUTE)
        finally:
            Path(f.name).unlink(missing_ok=True)


def restart():
    subprocess.run(["docker", "restart", "--timeout", "30", APP], check=True, timeout=90)
    for _ in range(30):
        conn = http.client.HTTPConnection("127.0.0.1", 18461, timeout=2)
        try:
            conn.request("GET", "/readyz")
            if conn.getresponse().status == 200:
                return
        except (OSError, http.client.HTTPException):
            pass
        finally:
            conn.close()
        time.sleep(1)
    raise TimeoutError("审核服务未就绪")


def switch(session, port):
    old = ROUTE.read_bytes()
    cfg = json.loads(old)
    urls = {p: f"http://127.0.0.1:{p}" for p in PORTS}
    if cfg["url"] not in urls.values() or cfg["url"] == urls[port] or ROUTE.is_symlink():
        raise ValueError("需要从另一条已知通道切换")
    check_gpu(port, cfg)
    drain(session, time.monotonic() + 18000)
    check_gpu(port, cfg)
    if ROUTE.read_bytes() != old or query(session, ACTIVE) != "0":
        raise RuntimeError("切换前状态已变化")
    new = json.dumps(dict(cfg, url=urls[port])).encode() + b"\n"
    replace_config(new)
    try:
        restart()
        check_gpu(port, cfg)
        if ROUTE.read_bytes() != new or query(session, "SELECT 1;") != "1":
            raise RuntimeError("切换未确认")
    except BaseException:
        # 失锁或外部改写后不能再重启，避免打断可能已接收的新任务。
        if ROUTE.read_bytes() == new and query(session, ACTIVE) == "0":
            replace_config(old)
            restart()
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("port", type=int, choices=PORTS)
    args = parser.parse_args()
    with (ROOT / "report-review-test/deploy.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        command = ["docker", "exec", "-i", "-e", "PGOPTIONS=-c statement_timeout=5000", DB,
                   "psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-U", "grade_business", "-d", "grade_business"]
        with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as session:
            switch(session, args.port)
    print("审核服务已切换，目标 OCR 健康检查通过。")


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        sys.exit(f"切换失败（{type(exc).__name__}），请保留两条通道并核对配置和服务状态。")
