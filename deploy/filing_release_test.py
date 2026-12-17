import copy
import sys
import io
import json
import runpy
import unittest
import urllib.error
from contextlib import redirect_stderr, redirect_stdout
from unittest.mock import Mock, patch

import filing_release as gate
import filing_push as push

WEB_SHA = "a" * 40
REVIEW_SHA = "b" * 40


class PushTest(unittest.TestCase):
    tag = "registry.invalid/unit/web:filing-reviewer-" + REVIEW_SHA + "-71-2"
    digest = "sha256:" + "c" * 64

    # 用途 在本机伪终端模拟 Docker 的覆盖式进度和最终回执，不访问镜像仓库。
    # 参数 self 是测试上下文，code 为合成子进程脚本，limits 为测试时限。
    # 返回值 子进程产生的验收结果或对应异常。
    def simulate(self, code, **limits):
        return push.transfer([sys.executable, "-c", code], self.tag, **limits)

    # 用途 确认分层状态可见，控制字符、登录信息和无关内容不进入发布回执。
    # 参数 self 为测试实例。
    # 返回值 无，进度、摘要或日志脱敏不符合时失败。
    def test_terminal_receipt(self):
        stream = ("private-fixture\n\x1b[2Kabcd1234ef56: Pushing [==>   ] 2MB/12MB\r"
                  "abcd1234ef56: Pushed\n" + self.tag.split(":")[1] +
                  ": digest: " + self.digest + " size: 856\n")
        output = io.StringIO()
        with redirect_stdout(output):
            receipt = self.simulate("import sys; assert sys.stdout.isatty(); print(" + repr(stream) + ")")
        self.assertEqual(receipt, (self.digest, "856"))
        self.assertIn("abcd1234ef56", output.getvalue())
        self.assertNotIn("private-fixture", output.getvalue())
        self.assertNotIn("digest:", output.getvalue())

    # 用途 验证标签不符、冲突摘要、鉴权失败和无回执都不能进入部署。
    # 参数 self 为测试实例。
    # 返回值 无，错误内容被放行时失败。
    def test_invalid_receipts(self):
        ok = self.tag.split(":")[1] + ": digest: " + self.digest + " size: 856"
        for output in ["Pushed", ok.replace("-71-2", "-72-2"),
                       ok + "\n" + ok.replace("c" * 64, "d" * 64)]:
            with self.assertRaises(ValueError):
                self.simulate("print(" + repr(output) + ")")
        with self.assertRaises(ValueError):
            self.simulate("print('unauthorized: denied'); exit(1)")

    # 用途 确保静默上传及时结束，等待刷屏不能续期，网络故障只重试同一候选。
    # 参数 self 为测试实例。
    # 返回值 无，超时、有限重试或身份检查失效时失败。
    def test_retry_and_timeout(self):
        with self.assertRaises(TimeoutError):
            self.simulate("import time; time.sleep(15)", idle=0.15)
        with self.assertRaises(TimeoutError):
            self.simulate("import time\nwhile True:\n print('abc123def456: Waiting'); time.sleep(.02)",
                          idle=0.2)
        result = (self.digest, "856")
        with patch.object(push, "transfer", side_effect=[TimeoutError(), result]) as send, \
                patch.object(push, "verify_image") as verify, patch.object(push.time, "sleep"):
            self.assertEqual(push.publish(self.tag, "id"), result)
            self.assertEqual(send.call_count, 2)
            self.assertEqual(verify.call_count, 2)
        for error, expected in [(ValueError(), 1), (TimeoutError(), 2)]:
            with patch.object(push, "transfer", side_effect=error) as send, \
                    patch.object(push, "verify_image"), patch.object(push.time, "sleep"):
                with self.assertRaises(type(error)):
                    push.publish(self.tag, "id")
                self.assertEqual(send.call_count, expected)

    # 用途 验证网络中断后，标签若已指向另一份镜像，第二次绝不推送。
    # 参数 self 是测试实例。
    # 返回值 无，镜像被替换仍发送或未按原标签检查时失败。
    def test_changed_image_stops_retry(self):
        with patch.object(push.subprocess, "check_output", side_effect=[
                self.digest + "\n", "sha256:" + "a" * 64 + "\n"]), \
                patch.object(push, "transfer", side_effect=ConnectionError("网络中断")) as send, \
                patch.object(push.time, "sleep"):
            with self.assertRaisesRegex(ValueError, "联测通过"):
                push.publish(self.tag, self.digest)
            send.assert_called_once_with(["docker", "push", self.tag], self.tag)

    # 用途 验证连接错误的重试分类，避免把不完整的非零退出伪装成推送成功。
    # 参数 self 是测试实例。
    # 返回值 无，退出码非零却能生成回执或永久失败被误判为网络错误时失败。
    def test_result_and_deadline(self):
        with self.assertRaises(ConnectionError):
            self.simulate("print('unexpected EOF'); exit(1)")
        with self.assertRaises(TimeoutError):
            self.simulate("import time; time.sleep(15)", total=0.15)
        with self.assertRaises(ValueError):
            self.simulate("print('private-fixture'); exit(1)")


class ReceiptTest(unittest.TestCase):
    # 用途 构造主线审核镜像已推送、切换未完成的受信作业。
    # 参数 self 为当前测试实例。
    # 返回值 无。
    def setUp(self):
        self.run = dict(id=71, run_attempt=2, event="workflow_run", head_branch="main",
                        head_repository={"full_name": gate.WEB}, status="completed",
                        path=".github/workflows/filing-reviewer-cd.yml", conclusion="failure")
        self.step = dict(name="按审核专属标签推送共享 ACR 仓库并固定摘要", conclusion="success",
                         started_at="2026-01-01T00:02:00Z", completed_at="2026-01-01T00:03:00Z")
        self.job = dict(name="release", id=97, run_id=71, run_attempt=2, steps=[self.step])
        self.digest = "sha256:" + "c" * 64
        self.line = (f"release\tUNKNOWN STEP\t2026-01-01T00:02:04.000Z filing-reviewer-{REVIEW_SHA}"
                     f"-71-2: digest: {self.digest} size: 856")

    # 用途 在隔离的工作流快照中定位可复用的固定摘要。
    # 参数 self 为当前测试实例，lines 为模拟的 GitHub 作业日志。
    # 返回值 可信摘要，证据不符合时为空。
    def receipt(self, lines):
        read = Mock(side_effect=[{"workflow_runs": [self.run]}, {"jobs": [self.job]}])
        return gate.recovery_digest(REVIEW_SHA, read, Mock(return_value=lines))

    # 用途 验证只能复用同一审核提交、同一次推送的唯一摘要。
    # 参数 self 为当前测试实例。
    # 返回值 无，错误接受同名镜像、其他提交或其他步骤时失败。
    def test_exact_receipt(self):
        self.assertEqual(self.receipt(self.line), self.digest)
        for bad in (self.line.replace(REVIEW_SHA, WEB_SHA), self.line.replace("-71-2", "-71-1"),
                    self.line.replace("filing-reviewer-", ""), self.line.replace("00:02:", "00:05:"),
                    self.line + "\n" + self.line.replace("c" * 64, "d" * 64)):
            self.assertEqual(self.receipt(bad), "")

    # 用途 拒绝非可信来源和缺少已成功推送步骤的历史记录。
    # 参数 self 为当前测试实例。
    # 返回值 无，错误复用分支、派生仓库或失败的推送时测试失败。
    def test_trusted_main(self):
        for key, value in (("head_branch", "dev"), ("event", "pull_request"),
                           ("path", ".github/workflows/ci-cd.yml"),
                           ("head_repository", {"full_name": "other/repo"})):
            with patch.dict(self.run, {key: value}):
                self.assertEqual(self.receipt(self.line), "")
        self.step["conclusion"] = "failure"
        self.assertEqual(self.receipt(self.line), "")


class ReleaseTest(unittest.TestCase):
    # 用途 构造两仓最新 main、发布任务和审核任务的只读快照。
    # 参数 self 为当前测试实例。
    # 返回值 无。
    def setUp(self):
        self.runs = {}
        self.jobs = {}
        for repo, sha, path, jobs in (
            (gate.WEB, WEB_SHA, "ci-cd.yml", ["image", "deploy"]),
            (gate.REVIEW, REVIEW_SHA, "ci.yml", ["verify"]),
        ):
            self.runs[repo] = dict(id=19, event="push", head_branch="main",
                                   head_sha=sha, head_repository={"full_name": repo},
                                   path=".github/workflows/" + path, status="completed",
                                   conclusion="success")
            self.jobs[repo] = [{"name": name, "conclusion": "success"} for name in jobs]

    # 用途 执行发布工作流的选择入口，使用内存中的两仓快照隔离 GitHub 请求。
    # 参数 self 为测试上下文，requested 为跨仓通知的版本，空串表示手动或计划补查。
    # 返回值 可供后续作业读取的实际输出。
    def resolve(self, requested):
        # 用途 以固定仓库和 API 路径查找测试快照。
        # 参数 request 为 GitHub API 请求，timeout 为请求超时秒数。
        # 返回值 与远端 API 相同结构的 JSON 响应流。
        def open_api(request, timeout):
            owner, name, path = request.full_url.split("/repos/", 1)[1].split("/", 2)
            return io.BytesIO(json.dumps(self.read(owner + "/" + name, path)).encode())

        output = io.StringIO()
        env = dict(GITHUB_SHA=WEB_SHA, REQUESTED_REVIEW_SHA=requested, GH_TOKEN="")
        with patch.dict(gate.os.environ, env), patch.object(gate.sys, "argv", [gate.__file__]), \
                patch.object(gate.urllib.request, "urlopen", side_effect=open_api), \
                redirect_stdout(output), redirect_stderr(io.StringIO()):
            runpy.run_path(gate.__file__, run_name="__main__")
        return output.getvalue()

    # 用途 防止旧通知误发其他版本，同时允许平台部署成功后的无参补查。
    # 参数 self 为发布测试上下文。
    # 返回值 无。
    def test_dispatch_pin(self):
        expected = f"platform={WEB_SHA}\nsha={REVIEW_SHA}\n"
        self.assertEqual(self.resolve("c" * 40), "")
        self.assertEqual(self.resolve(REVIEW_SHA), expected)
        self.runs[gate.WEB]["status"] = "in_progress"
        self.assertEqual(self.resolve(REVIEW_SHA), "")
        self.runs[gate.WEB]["status"] = "completed"
        self.assertEqual(self.resolve(""), expected)
        self.jobs[gate.REVIEW][0]["conclusion"] = "failure"
        self.assertEqual(self.resolve(REVIEW_SHA), "")

    # 用途 拒绝格式无效的通知，避免误按无参补查处理。
    # 参数 self 为发布测试上下文。
    # 返回值 无。
    def test_malformed_dispatch(self):
        with self.assertRaises(SystemExit):
            self.resolve("main")

    # 用途 在不联网的环境验证发布顺序。
    # 参数 self 为当前测试实例，web 和 reviewer 为待部署的两个不可变版本。
    # 返回值 门禁授权的审核版本，等待时为 None。
    def select(self, web=WEB_SHA, reviewer=None):
        return gate.select(web, reviewer, self.read)

    # 用途 提供 GitHub main、工作流与作业响应。
    # 参数 self 为测试实例，repo 为仓库，path 为查询路径。
    # 返回值 对应响应副本，意外请求导致测试失败。
    def read(self, repo, path):
        if path == "commits/main":
            return {"sha": WEB_SHA if repo == gate.WEB else REVIEW_SHA}
        if path.startswith("actions/workflows/"):
            return {"workflow_runs": [copy.deepcopy(self.runs[repo])]}
        if path.startswith("actions/runs/19/jobs"):
            return {"jobs": copy.deepcopy(self.jobs[repo])}
        self.fail(path)

    # 用途 验证平台先就绪或引擎先就绪最终只能部署双通过的最新版本。
    # 参数 self 为发布测试上下文。
    # 返回值 无。
    def test_either_order(self):
        for repo in self.runs:
            self.runs[repo]["status"] = "in_progress"
            self.assertIsNone(self.select())
            self.runs[repo]["status"] = "completed"
            self.assertEqual(self.select(), (WEB_SHA, REVIEW_SHA))

    # 用途 拒绝过期运行、非主线来源、失败重跑和其他工作流。
    # 参数 self 为发布测试上下文。
    # 返回值 无。
    def test_stale_or_untrusted(self):
        self.assertIsNone(self.select(web="e" * 40))
        self.assertIsNone(self.select(reviewer="c" * 40))
        for repo, run in self.runs.items():
            for key, value in dict(conclusion="failure", event="pull_request", head_branch="topic",
                                   head_sha="d"*40, path="other.yml",
                                   head_repository={"full_name":"other/fork"}).items():
                with self.subTest(repo=repo, key=key):
                    original, run[key] = run[key], value
                    self.assertIsNone(self.select())
                    run[key] = original

    # 用途 仅当整次平台发布被明确略过时，才采用上次成功的运行版本。
    # 参数 self 为发布测试上下文。
    # 返回值 无。
    def test_report_only(self):
        previous = dict(self.runs[gate.WEB], id=18, head_sha="c"*40)
        original = self.read

        # 用途 构造报告独立发布及前次平台上线记录。
        # 参数 repo 为目标仓库，path 为查询路径。
        # 返回值 额外包含上一版的运行数据。
        def history(repo, path):
            if path.startswith("actions/runs/18/"):
                return {"jobs": self.jobs[gate.WEB]}
            if repo == gate.WEB and path.startswith("actions/runs/19/"):
                return {"jobs": [dict(job, conclusion="skipped") for job in self.jobs[repo]]}
            result = original(repo, path)
            if repo == gate.WEB and "workflow_runs" in result:
                result["workflow_runs"].append(previous)
            return result

        self.assertEqual(gate.select(WEB_SHA, read=history), ("c"*40, REVIEW_SHA))
        self.runs[gate.WEB]["conclusion"] = "failure"
        self.assertIsNone(gate.select(WEB_SHA, read=history))

    # 用途 验证平台先合入时等待审核仓首次发布，其他 API 异常仍需报告。
    # 参数 self 为发布测试上下文。
    # 返回值 无。
    def test_first_release(self):
        for code in (404, 503):
            read = Mock(side_effect=[
                {"sha": WEB_SHA}, {"workflow_runs": [self.runs[gate.WEB]]},
                {"jobs": self.jobs[gate.WEB]}, {"sha": REVIEW_SHA},
                urllib.error.HTTPError("ci.yml", code, "unavailable", {}, None),
            ])
            if code == 404:
                self.assertIsNone(gate.select(WEB_SHA, read=read))
            else:
                with self.assertRaises(urllib.error.HTTPError):
                    gate.select(WEB_SHA, read=read)

    # 用途 核对平台自带令牌无法访问另一公开仓时只退回公开读取。
    # 参数 self 为隔离测试上下文。
    # 返回值 无。
    def test_public_read(self):
        auth = []

        # 用途 模拟跨仓访问被拒和只读查询。
        # 参数 request 为 GitHub 请求，timeout 为访问时限。
        # 返回值 首次拒绝，第二次返回公开主线响应。
        def open_api(request, timeout):
            auth.append(request.has_header("Authorization"))
            if len(auth) == 1:
                raise urllib.error.HTTPError(request.full_url, 403, "denied", {}, None)
            return io.BytesIO(b'{"sha":"public"}')

        with patch.dict(gate.os.environ, GH_TOKEN="fixture"), patch.object(
                gate.urllib.request, "urlopen", side_effect=open_api):
            self.assertEqual(gate.read_api(gate.REVIEW, "commits/main")["sha"], "public")
            self.assertEqual(auth, [True, False])

    # 用途 防止跳过部署或未实际验收的绿色工作流放行。
    # 参数 self 为发布测试上下文。
    # 返回值 无。
    def test_skipped_job(self):
        for jobs in self.jobs.values():
            jobs[-1]["conclusion"] = "skipped"
            self.assertIsNone(self.select())
            jobs[-1]["conclusion"] = "success"


if __name__ == "__main__":
    unittest.main()
