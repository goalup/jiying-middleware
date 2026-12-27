// config.go: YAML 配置加载、HTTP/代理/指标配置读取与默认值处理。
package core

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"jiying/middleware/utils"
)

const confFileName = "config.yaml"

const defaultHTTPBind = "127.0.0.1"

const defaultTrustedProxies = "127.0.0.1,::1"

func initYamlConf() {
	text := ReadYaml(filepath.Join(utils.GetResHome(), confFileName))
	applyYamlConf(text)
}

// yamlConf 对应 config.yaml；字段名与桶中配置键保持一致，启动时同步。
type yamlConf struct {
	HTTP struct {
		Port           int    `yaml:"port"`
		Bind           string `yaml:"bind"`
		Cert           string `yaml:"certFile"`
		Key            string `yaml:"keyFile"`
		Public         string `yaml:"team_publicip_api"`
		Local          string `yaml:"local_host"`
		TrustedProxies string `yaml:"trusted_proxies"`
	} `yaml:"http"`
	Metrics struct {
		AllowAnonymous *bool `yaml:"allow_anonymous"`
	} `yaml:"metrics"`
	System struct {
		UpdateSource string `yaml:"UpdateSource"`
		AutoCheck    *bool  `yaml:"AutoCheck"`
	} `yaml:"system"`
}

// applyYamlConf 把配置文件同步进应用桶，保证编辑 config.yaml 后重启即可生效。
func applyYamlConf(text string) {
	if BucketApp == nil || strings.TrimSpace(text) == "" {
		return
	}
	var conf yamlConf
	if err := yaml.Unmarshal([]byte(text), &conf); err != nil {
		GetMyLog().Warn("配置文件解析失败: %v", err)
		return
	}
	if conf.HTTP.Port > 0 {
		BucketApp.Set("port", conf.HTTP.Port)
	}
	BucketApp.Set("bind", strings.TrimSpace(conf.HTTP.Bind))
	BucketApp.Set("certFile", strings.TrimSpace(conf.HTTP.Cert))
	BucketApp.Set("keyFile", strings.TrimSpace(conf.HTTP.Key))
	BucketApp.Set("team_publicip_api", strings.TrimSpace(conf.HTTP.Public))
	BucketApp.Set("local_host", strings.TrimSpace(conf.HTTP.Local))
	BucketApp.Set("trusted_proxies", strings.TrimSpace(conf.HTTP.TrustedProxies))
	if conf.Metrics.AllowAnonymous != nil {
		BucketApp.Set("metrics.allow_anonymous", *conf.Metrics.AllowAnonymous)
	} else {
		BucketApp.Set("metrics.allow_anonymous", false)
	}
	if strings.TrimSpace(conf.System.UpdateSource) != "" {
		BucketApp.Set("UpdateSource", strings.TrimSpace(conf.System.UpdateSource))
	}
	if conf.System.AutoCheck != nil {
		BucketApp.Set("AutoCheck", *conf.System.AutoCheck)
	}
}

// HTTPBind 返回实际监听地址：环境变量 JIYING_BIND 优先于 config.yaml，默认仅监听回环。
func HTTPBind() string {
	bind := ""
	if BucketApp != nil {
		bind = strings.TrimSpace(BucketApp.GetString("bind"))
	}
	if bind == "" {
		bind = defaultHTTPBind
	}
	if v := strings.TrimSpace(os.Getenv("JIYING_BIND")); v != "" {
		bind = v
	}
	return bind
}

// TrustedProxies 返回可信代理列表：环境变量优先于 config.yaml，默认只信任本机回环代理。
func TrustedProxies() []string {
	raw := ""
	if BucketApp != nil {
		raw = strings.TrimSpace(BucketApp.GetString("trusted_proxies"))
	}
	if raw == "" {
		raw = defaultTrustedProxies
	}
	if v := strings.TrimSpace(os.Getenv("JIYING_TRUSTED_PROXIES")); v != "" {
		raw = v
	}
	out := make([]string, 0, 4)
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

// MetricsAllowAnonymous 报告是否显式允许匿名访问就绪探针与指标。
func MetricsAllowAnonymous() bool {
	if BucketApp != nil && BucketApp.GetBool("metrics.allow_anonymous") {
		return true
	}
	v := strings.TrimSpace(os.Getenv("JIYING_METRICS_ALLOW_ANONYMOUS"))
	return v == "1" || strings.EqualFold(v, "true")
}

func ReadYaml(path string) string {
	data, err := os.ReadFile(path)
	if err == nil {
		text := string(data)
		if len(strings.TrimSpace(text)) == 0 {
			GetMyLog().Warn("配置文件 %s 内容为空", path)
		}
		return text
	}
	dir := filepath.Dir(path)
	if mdErr := os.MkdirAll(dir, 0o700); mdErr != nil {
		GetMyLog().Error("创建配置目录失败 %s: %v", dir, mdErr)
		return ""
	}
	content := defaultConfYaml()
	if f, openErr := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); openErr == nil {
		_, _ = f.WriteString(content)
		_ = f.Close()
		GetMyLog().Info("已生成默认配置文件 %s", path)
		return content
	}
	return ""
}

func defaultConfYaml() string {
	return `# 即应中间件配置文件
# 注意：修改后需重启服务生效

http:
  # 授权配置
  port: 8080               # Http 服务端口（也可用环境变量 JIYING_PORT 覆盖）
  bind: 127.0.0.1          # 监听地址，默认仅本机；容器内需设为 0.0.0.0（也可用 JIYING_BIND 覆盖）
  trusted_proxies: "127.0.0.1,::1" # 可信反向代理 IP/CIDR，逗号分隔（也可用 JIYING_TRUSTED_PROXIES 覆盖）
  certFile: ""             # HTTPS 证书文件（配置后自动启用 TLS）
  keyFile: ""              # HTTPS 私钥文件
  team_publicip_api: ""    # 公网 IP 查询接口
  local_host: ""           # 内网地址

metrics:
  allow_anonymous: false   # true 时允许匿名访问 /readyz 与 /metrics；默认需 JIYING_METRICS_TOKEN

system:
  # 系统配置
  UpdateSource: ""         # 更新源
  AutoCheck: true          # 自动检查更新
`
}
