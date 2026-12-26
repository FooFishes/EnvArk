// Package usererr words errors for the terminal in the terms the developer
// knows: envark shows them directly, and envarkd hands them to envark. The
// errors keep their cause, so callers still tell them apart with errors.Is
// and api.Status.
package usererr

import (
	"errors"
	"net/url"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/project"
)

// Wrap is an error reading en or zh that still matches err.
func Wrap(err error, en, zh string) error {
	return Wrapf(err, en, zh)
}

// Wrapf is Wrap with formats that take the same arguments.
func Wrapf(err error, en, zh string, args ...any) error {
	if err == nil {
		return nil
	}
	return i18n.Wrap(err, i18n.Textf(en, zh, args...))
}

// Server turns an error of a request to the server into a message that
// names the cause; cfg, when set, names the project and environment read.
// Errors it does not know are returned as they are.
func Server(err error, cfg *project.Config) error {
	if err == nil {
		return nil
	}
	switch api.Code(err) {
	case "unauthenticated":
		return Wrap(err, "your login is no longer valid or was revoked; run envark login again", "登录已失效或已被吊销：重新执行 envark login")
	case "cli_not_allowed", "machine_not_allowed":
		return Wrap(err, "these credentials can't be used for this", "当前凭据不能执行此操作")
	case "reauth_required":
		return Wrap(err, "this needs you to verify your identity again, which only works in the web console", "这个操作需要重新验证身份，只能在 Web 控制台执行")
	case "forbidden":
		if cfg != nil && cfg.Environment != "" && cfg.Environment != "—" {
			return Wrapf(err, "you don't have permission to read environment %s/%s", "没有读取 %s/%s 环境的权限", cfg.Project, cfg.Environment)
		}
		return Wrap(err, "you don't have permission to read this environment", "没有读取这个环境的权限")
	case "not_found":
		if cfg != nil {
			return Wrapf(err, "organization %s has no project %s or environment %s, or you don't have permission to view them", "找不到组织 %s 中的项目 %s 或环境 %s，或没有查看权限", cfg.Org, cfg.Project, cfg.Environment)
		}
		return Wrap(err, "project or environment not found, or you don't have permission to view it", "找不到所指的项目或环境，或没有查看权限")
	case "folder_not_found":
		if cfg != nil {
			return Wrapf(err, "the linked folder %s doesn't exist in environment %s/%s", "绑定的文件夹 %s 在 %s/%s 环境中不存在", cfg.FolderOrRoot(), cfg.Project, cfg.Environment)
		}
		return Wrap(err, "the linked folder doesn't exist", "绑定的文件夹不存在")
	case "sealed":
		return Wrap(err, "the server is still sealed, so secrets can't be read yet", "服务端尚未解封，暂时无法读取密钥")
	case "invalid_credentials":
		return Wrap(err, "wrong Client ID or Secret for the machine identity", "机器身份的 Client ID 或 Secret 不正确")
	case "ip_not_allowed":
		return Wrap(err, "this machine's address is not on the IP allowlist of the machine identity", "本机地址不在机器身份的 IP 白名单内")
	case "approle_expired":
		return Wrap(err, "the AppRole has expired", "AppRole 已过期")
	case "oidc_token_invalid", "oidc_claims_mismatch", "oidc_rule_ambiguous":
		return Wrapf(err, "OIDC federation failed: %v", "OIDC 联邦认证失败：%v", err)
	}
	if api.Status(err) == 401 {
		return Wrap(err, "your login is no longer valid; run envark login again", "登录已失效：重新执行 envark login")
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		server := ue.URL
		if u, perr := url.Parse(ue.URL); perr == nil {
			server = u.Scheme + "://" + u.Host
		}
		return Wrapf(err, "can't reach the server at %s (%v)", "无法连接服务端 %s（%v）", server, ue.Err)
	}
	return err
}
