package lab

import (
	"strings"
	"testing"
)

func TestCleanReadme(t *testing.T) {
	in := strings.Join([]string{
		"# Struts2 RCE（CVE-2017-5638）",
		"",
		"[中文版本(Chinese version)](README.zh-cn.md)",
		"",
		"## Environment Setup",
		"",
		"Execute the following command to start the Struts2 2.3.30：",
		"",
		"```",
		"docker compose build",
		"docker compose up -d",
		"```",
		"",
		"After successfully running the commands above, visit `http://your-ip:8080`. If not, run `docker compose up -d` again.",
		"",
		"## Exploit",
		"",
		"See [远程命令执行](https://example.com/a)，then run:",
		"",
		"```",
		"docker compose exec web ls /tmp",
		"GET /阮严灵 HTTP/1.1",
		"```",
		"",
	}, "\n")
	want := strings.Join([]string{
		"# Struts2 RCE (CVE-2017-5638)",
		"",
		"## Environment Setup",
		"",
		"Once the lab is running, visit `http://your-ip:8080`.",
		"",
		"## Exploit",
		"",
		"See [example.com](https://example.com/a), then run:",
		"",
		"```",
		"docker compose exec web ls /tmp",
		"GET /阮严灵 HTTP/1.1",
		"```",
		"",
	}, "\n")
	if got := CleanReadme(in); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestCleanReadmeDropsEmptySetupSection(t *testing.T) {
	in := "# T\n\n## Environment\n\nRun:\n\n```\nTARGET_IP=<your-ip> docker compose up -d\n```\n\n## Exploit\n\nGo.\n"
	want := "# T\n\n## Exploit\n\nGo.\n"
	if got := CleanReadme(in); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
