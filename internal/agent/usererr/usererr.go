// Package usererr words errors for the terminal in the terms the developer
// knows: envark shows them directly, and envarkd hands them to envark. The
// errors keep their cause, so callers still tell them apart with errors.Is
// and api.Status.
package usererr

import (
	"errors"
	"fmt"
	"net/url"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/project"
)

type wrapped struct {
	msg string
	err error
}

func (w *wrapped) Error() string { return w.msg }
func (w *wrapped) Unwrap() error { return w.err }

// Wrap is an error reading msg that still matches err.
func Wrap(err error, msg string) error {
	if err == nil {
		return nil
	}
	return &wrapped{msg: msg, err: err}
}

// Wrapf is Wrap with a format.
func Wrapf(err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	return &wrapped{msg: fmt.Sprintf(format, args...), err: err}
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
		return Wrap(err, "登录已失效或已被吊销：重新执行 envark login")
	case "cli_not_allowed", "machine_not_allowed":
		return Wrap(err, "当前凭据不能执行此操作")
	case "reauth_required":
		return Wrap(err, "这个操作需要重新验证身份，只能在 Web 控制台执行")
	case "forbidden":
		if cfg != nil && cfg.Environment != "" && cfg.Environment != "—" {
			return Wrapf(err, "没有读取 %s/%s 环境的权限", cfg.Project, cfg.Environment)
		}
		return Wrap(err, "没有读取这个环境的权限")
	case "not_found":
		if cfg != nil {
			return Wrapf(err, "找不到组织 %s 中的项目 %s 或环境 %s，或没有查看权限", cfg.Org, cfg.Project, cfg.Environment)
		}
		return Wrap(err, "找不到所指的项目或环境，或没有查看权限")
	case "folder_not_found":
		if cfg != nil {
			return Wrapf(err, "绑定的文件夹 %s 在 %s/%s 环境中不存在", cfg.FolderOrRoot(), cfg.Project, cfg.Environment)
		}
		return Wrap(err, "绑定的文件夹不存在")
	case "sealed":
		return Wrap(err, "服务端尚未解封，暂时无法读取密钥")
	case "invalid_credentials":
		return Wrap(err, "机器身份的 Client ID 或 Secret 不正确")
	case "ip_not_allowed":
		return Wrap(err, "本机地址不在机器身份的 IP 白名单内")
	case "approle_expired":
		return Wrap(err, "AppRole 已过期")
	case "oidc_token_invalid", "oidc_claims_mismatch", "oidc_rule_ambiguous":
		return Wrapf(err, "OIDC 联邦认证失败：%v", err)
	}
	if api.Status(err) == 401 {
		return Wrap(err, "登录已失效：重新执行 envark login")
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		server := ue.URL
		if u, perr := url.Parse(ue.URL); perr == nil {
			server = u.Scheme + "://" + u.Host
		}
		return Wrapf(err, "无法连接服务端 %s（%v）", server, ue.Err)
	}
	return err
}
