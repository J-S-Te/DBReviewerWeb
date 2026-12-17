"""在回环地址审核合成材料，禁止文本和图像外发。"""
import http.client
import io
import json
import os
import sys
import zipfile

port, expected = sys.argv[1:3]
conn = http.client.HTTPConnection("127.0.0.1", int(port), timeout=20)
conn.request("GET", "/version")
probe = conn.getresponse()
identity = json.load(probe)
if (probe.status != 200 or identity.get("service") != "DBFilingReviewer"
        or identity.get("revision") != expected or identity.get("apiVersion") != "v1"):
    raise SystemExit("审核引擎构建身份不符")

headers = {"Authorization": "Bearer " + os.environ["REVIEW_SERVICE_TOKEN"]}
conn.request("GET", "/v1/profile", headers=headers)
profile_response = conn.getresponse()
profile = json.load(profile_response)
if (profile_response.status != 200 or profile.get("revision") != expected
        or not profile.get("profile")
        or ("--model" in sys.argv and profile.get("textEnabled") is not True)):
    raise SystemExit("审核服务能力或版本不符")

documents = {
    "form": ("filing_form", "表三（1/1）定级对象定级情况",
             [["定级时间", "2025年11月4日"], ["填表日期", "2025年11月3日"]]),
    "report": ("classification_report", "测试系统网络安全等级保护定级报告", []),
}
manifest = {"attachments": [{"id": key, "kind": doc[0]} for key, doc in documents.items()]}
body = bytearray(b'--audit\r\nContent-Disposition: form-data; name="manifest"\r\n\r\n')
body.extend(json.dumps(manifest).encode())
for key, (_, title, rows) in documents.items():
    data = io.BytesIO()
    text = "<w:p><w:r><w:t>{}</w:t></w:r></w:p>"
    cells = "".join("<w:tr>" + "".join(f"<w:tc>{text.format(value)}</w:tc>" for value in row)
                    + "</w:tr>" for row in rows)
    table = f"<w:tbl>{cells}</w:tbl>" if cells else ""
    xml = ('<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
           f'<w:body>{text.format(title)}{table}</w:body></w:document>')
    with zipfile.ZipFile(data, "w") as archive:
        archive.writestr("word/document.xml", xml)
    body.extend((f'\r\n--audit\r\nContent-Disposition: form-data; name="{key}"; '
                 f'filename="{key}.docx"\r\n\r\n').encode())
    body.extend(data.getvalue())
body.extend(b"\r\n--audit--\r\n")
conn.request("POST", "/v1/audits", body, {
    **headers,
    "Content-Type": "multipart/form-data; boundary=audit",
    "X-Reviewer-Revision": expected,
})
response = conn.getresponse()
if response.status != 200 or response.getheader("X-Reviewer-Revision") != expected:
    raise SystemExit("审核请求未命中预期版本")
result = json.load(response)
if (result["mode"] != "local" or result["calls"] != 0 or len(result["checks"]) != 12
        or not any(item["conclusion"] == "defect" and "定级时间" in item["reason"]
                   and any(ref["attachmentId"] == "form" and "段" in ref["location"]
                           for ref in item["evidence"]) for item in result["coverage"]["conclusions"])):
    raise SystemExit("离线审核未返回带原件坐标的日期冲突")
