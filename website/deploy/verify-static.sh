#!/usr/bin/env bash
set -uo pipefail

BASE_URL=${1:-http://127.0.0.1:8080}
MODE=${2:-stage-a}
SITE_ROOT=${SITE_ROOT:-/var/www/agentsql/current/public}
local_only=0

if [[ ${1:-} == --root ]]; then
  [[ $# -ge 2 ]] || { echo "用法: $0 --root <public目录>" >&2; exit 2; }
  SITE_ROOT=$2
  local_only=1
elif [[ -d ${1:-} ]]; then
  SITE_ROOT=$1
  local_only=1
fi

[[ -d $SITE_ROOT ]] || { echo "静态站目录不存在: $SITE_ROOT" >&2; exit 2; }
SITE_ROOT=$(cd -- "$SITE_ROOT" && pwd)

pass_count=0
fail_count=0
tmp_dir=$(mktemp -d)
trap 'rm -rf -- "$tmp_dir"' EXIT

pass() { printf 'PASS  %s\n' "$1"; pass_count=$((pass_count + 1)); }
fail() { printf 'FAIL  %s\n' "$1"; fail_count=$((fail_count + 1)); }

fetch() {
  local url=$1 name=$2
  curl -ksS -D "$tmp_dir/$name.headers" -o "$tmp_dir/$name.body" -w '%{http_code}' "$url" 2>"$tmp_dir/$name.error" || true
}

if [[ $local_only -eq 0 ]]; then
  status=$(fetch "$BASE_URL/" home)
  [[ $status == 200 ]] && pass "首页返回 200" || fail "首页返回状态为 $status（期望 200）"

  status=$(fetch "$BASE_URL/demo/" demo_landing)
  if [[ $status == 200 ]] && grep -q '仅使用合成数据' "$tmp_dir/demo_landing.body" && grep -q '禁止输入真实数据或秘密' "$tmp_dir/demo_landing.body"; then
    pass "未登录可访问 /demo/ 静态演示入口"
  else
    fail "/demo/ 状态或安全须知不正确（状态 $status）"
  fi

  status=$(fetch "$BASE_URL/en/" english_home)
  if [[ $status == 200 ]] && grep -Fq '<html lang="en">' "$tmp_dir/english_home.body" &&
    grep -Fq 'Independent AI data Q&amp;A' "$tmp_dir/english_home.body" &&
    grep -Fq 'MCP security gateway' "$tmp_dir/english_home.body"; then
    pass "英文首页返回 200"
  else
    fail "英文首页状态或内容不正确（状态 $status）"
  fi

  status=$(fetch "$BASE_URL/en/demo/" english_demo)
  if [[ $status == 200 ]] && grep -q 'Never enter real data or secrets' "$tmp_dir/english_demo.body"; then
    pass "英文 Demo 安全落地页返回 200"
  else
    fail "英文 Demo 安全落地页状态或内容不正确（状态 $status）"
  fi

  status=$(fetch "$BASE_URL/demo/console" demo_entry)
  if [[ $status == 302 ]] && grep -Eiq '^location:[[:space:]]*(https://agentsql\.cn)?/demo/qa/[[:space:]]*$' "$tmp_dir/demo_entry.headers"; then
    pass "/demo/console 跳转到静态问数页"
  else
    fail "/demo/console 未返回到静态问数页的 302（状态 $status）"
  fi

  status=$(fetch "$BASE_URL/not-found-for-static-check" missing)
  if [[ $status == 404 ]] && grep -q '页面不存在' "$tmp_dir/missing.body"; then pass "自定义 404 页面返回 404"; else fail "自定义 404 状态或内容不正确"; fi

  for path in '/.git/config' '/.env' '/deploy/Caddyfile'; do
    key=$(printf '%s' "$path" | tr '/.' '__')
    status=$(fetch "$BASE_URL$path" "$key")
    [[ $status == 404 ]] && pass "$path 被隐藏为 404" || fail "$path 返回 $status（期望 404）"
  done

  headers="$tmp_dir/home.headers"
  for spec in 'content-security-policy:' 'x-frame-options: *DENY' 'x-content-type-options: *nosniff' 'referrer-policy: *strict-origin-when-cross-origin'; do
    if grep -Eiq "^$spec" "$headers"; then pass "安全响应头存在: ${spec%%:*}"; else fail "缺少安全响应头: ${spec%%:*}"; fi
  done

  status=$(fetch "$BASE_URL/assets/" directory)
  if [[ $status != 200 ]] && ! grep -Eqi '<title>Index of|directory listing' "$tmp_dir/directory.body"; then pass "目录列举未启用"; else fail "assets 目录疑似可列举"; fi

  if [[ $MODE == --stage-b || $MODE == stage-b ]]; then
    status=$(curl -sS -o /dev/null -w '%{http_code}' http://agentsql.cn/ || true)
    if [[ $status == 301 || $status == 308 ]]; then pass "HTTP 跳转到 HTTPS"; else fail "HTTP 返回 $status（期望 301/308）"; fi
    status=$(fetch 'https://agentsql.cn/' stage_b_https)
    [[ $status == 200 ]] && pass "HTTPS 首页返回 200" || fail "HTTPS 首页返回 $status"
    if grep -Eiq '^strict-transport-security: *max-age=300' "$tmp_dir/stage_b_https.headers"; then pass "HSTS 初始 max-age=300"; else fail "缺少阶段 B HSTS"; fi
    status=$(curl -sS -o /dev/null -w '%{http_code}' 'https://www.agentsql.cn/verify-www-path?source=stage-b' || true)
    [[ $status == 301 ]] && pass "www 使用 301 跳转到主域" || fail "www 返回 $status（期望 301）"
    status=$(fetch 'https://demo.agentsql.cn/' former_demo)
    if [[ $status == 302 ]] && grep -Eiq '^location:[[:space:]]*https://agentsql\.cn/demo/qa/[[:space:]]*$' "$tmp_dir/former_demo.headers"; then
      pass "旧演示域名跳转到静态问数页"
    else
      fail "旧演示域名未跳转到静态问数页（状态 $status）"
    fi
    for path in /api/v1/auth/login /mcp /readyz; do
      status=$(fetch "https://demo.agentsql.cn$path" former_api)
      [[ $status == 404 ]] && pass "旧演示域名 $path 返回 404" || fail "旧演示域名 $path 返回 $status（期望 404）"
    done
  else
    pass "阶段 A：跳过公网 HTTPS 与跳转检查"
  fi
else
  pass "本地模式：跳过 HTTP、TLS 与响应头检查"
fi

demo_page="$SITE_ROOT/demo/index.html"
if [[ -f $demo_page ]] && grep -q '静态问数演示' "$demo_page" && grep -q '仅使用合成数据' "$demo_page" && grep -q '浏览器内完成' "$demo_page" && grep -q '禁止输入真实数据或秘密' "$demo_page" && grep -q 'href="/demo/qa/"' "$demo_page"; then
  pass "Demo 落地页明确标注静态演示并指向本地样例"
else
  fail "Demo 落地页缺失或安全边界不完整"
fi

if [[ -f $SITE_ROOT/en/index.html ]] && grep -q 'hreflang="zh-CN"' "$SITE_ROOT/en/index.html" && [[ -f $SITE_ROOT/en/demo/index.html ]] && grep -q 'Never enter real data or secrets' "$SITE_ROOT/en/demo/index.html"; then
  pass "英文首页与 Demo 安全须知存在"
else
  fail "英文首页或 Demo 安全须知缺失"
fi

if [[ -f $SITE_ROOT/demo/qa/index.html ]] && [[ -f $SITE_ROOT/en/demo/qa/index.html ]] && [[ -f $SITE_ROOT/assets/qa-demo.js ]] && \
  grep -q '未接入真实大模型或数据库' "$SITE_ROOT/demo/qa/index.html" && \
  grep -q 'No live model or database connected' "$SITE_ROOT/en/demo/qa/index.html" && \
  grep -q '页面不会发送问题' "$SITE_ROOT/demo/qa/index.html" && \
  ! grep -Eq 'fetch\(|XMLHttpRequest|WebSocket|EventSource|sendBeacon' "$SITE_ROOT/assets/qa-demo.js"; then
  pass "双语问数演示明确标注模拟，浏览器脚本不发起网络请求"
else
  fail "双语模拟问数边界或静态脚本检查失败"
fi

# 预览阶段：主页与 demo 均 noindex，robots 全 Disallow
if grep -q '<meta name="robots" content="noindex,nofollow">' "$SITE_ROOT/index.html" && grep -q '<meta name="robots" content="noindex,nofollow">' "$demo_page" && grep -q '^Disallow: /$' "$SITE_ROOT/robots.txt"; then
  pass "预览阶段 meta 与 robots.txt 保持 noindex"
# 已发布阶段：主页 index,follow，demo 保持 noindex，robots 允许但 Disallow /demo
elif grep -q '<meta name="robots" content="index,follow">' "$SITE_ROOT/index.html" && grep -q '<meta name="robots" content="noindex,nofollow">' "$demo_page" && grep -q '^Allow: /$' "$SITE_ROOT/robots.txt" && grep -qE '^Disallow: /demo/?$' "$SITE_ROOT/robots.txt"; then
  pass "已发布阶段主页可收录、demo 保持 noindex"
else
  fail "robots 闸门状态不一致（预览或发布状态必须二选一且自洽）"
fi

if grep -q 'rel="canonical" href="https://agentsql.cn/"' "$SITE_ROOT/index.html" && grep -q 'property="og:url" content="https://agentsql.cn/"' "$SITE_ROOT/index.html" && grep -q '<loc>https://agentsql.cn/</loc>' "$SITE_ROOT/sitemap.xml"; then
  pass "canonical、Open Graph URL 与 sitemap 使用 agentsql.cn"
else
  fail "canonical、Open Graph URL 或 sitemap 域名不统一"
fi

origin_fail=0
while IFS= read -r hit; do
  case "$hit" in
    https://agentsql.cn/*|https://github.com/*|https://raw.githubusercontent.com/*|https://gitee.com/dbaer/agentsql|https://beian.miit.gov.cn*|https://beian.mps.gov.cn*|http://127.0.0.1:*|mailto:*) ;;
    https://gitee.com/dbaer/agentsql/*)
      # Only project documents, release pages and the tagged quickstart script.
      mirror_path=${hit#https://gitee.com/dbaer/agentsql/}
      if [[ $mirror_path =~ ^blob/(main|v[0-9]+\.[0-9]+\.[0-9]+)/docs/(en/)?[a-zA-Z0-9_-][a-zA-Z0-9_.-]*\.md(#[^/?#]+)?$ ||
            $mirror_path =~ ^blob/main/(LICENSE|NOTICE|SECURITY(\.en)?\.md)$ ||
            $mirror_path =~ ^releases(/tag/v[0-9]+\.[0-9]+\.[0-9]+)?$ ||
            $mirror_path =~ ^raw/v[0-9]+\.[0-9]+\.[0-9]+/scripts/quickstart\.sh$ ]]; then
        continue
      fi
      printf '      非白名单引用: %s\n' "$hit"; origin_fail=1 ;;
    *) printf '      非白名单引用: %s\n' "$hit"; origin_fail=1 ;;
  esac
done < <(grep -RhoE --include='*.html' --include='security.txt' 'https?://[^"<>()[:space:]]+|mailto:[^"<>()[:space:]]+' "$SITE_ROOT" 2>/dev/null | sort -u)
[[ $origin_fail -eq 0 ]] && pass "HTML 外部引用仅含同源、GitHub、Gitee 项目镜像、备案站、回环地址与邮箱" || fail "发现非白名单外部引用"

if grep -RniE --include='*.html' --include='*.css' '@import|url\(|preconnect|<iframe' "$SITE_ROOT" >/dev/null; then
  fail "发现 @import、url()、preconnect 或 iframe"
else
  pass "未发现远程样式导入、预连接或 iframe"
fi

reference_fail=0
validate_reference() {
  local raw=$1 source_file=$2 label=$3 target path fragment candidate
  target=${raw//&amp;/&}
  if [[ -z $target ]]; then
    printf '      空引用: %s (%s)\n' "$label" "$source_file"
    reference_fail=1
    return
  fi
  case "$target" in
    data:*|mailto:*|tel:*) return ;;
    https://agentsql.cn/*) target=/${target#https://agentsql.cn/} ;;
    http://*|https://*) return ;;
    //*) printf '      协议相对引用不允许: %s\n' "$target"; reference_fail=1; return ;;
  esac

  fragment=
  if [[ $target == *#* ]]; then
    fragment=${target#*#}
    target=${target%%#*}
  fi
  target=${target%%\?*}

  if [[ -z $target ]]; then
    candidate=$source_file
  elif [[ $target == / ]]; then
    candidate="$SITE_ROOT/index.html"
  elif [[ $target == /* ]]; then
    path=${target#/}
    candidate="$SITE_ROOT/$path"
  else
    candidate="$(dirname -- "$source_file")/$target"
  fi
  [[ $candidate == */ ]] && candidate="${candidate}index.html"

  if [[ $candidate != "$SITE_ROOT"/* ]]; then
    printf '      引用越出站点根目录: %s (%s)\n' "$raw" "$source_file"
    reference_fail=1
    return
  fi
  if [[ ! -f $candidate ]]; then
    printf '      缺失引用: %s -> %s (%s)\n' "$raw" "$candidate" "$label"
    reference_fail=1
    return
  fi
  if [[ -n $fragment ]] && ! grep -Eq "[[:space:]]id=[\"']$fragment[\"']" "$candidate"; then
    printf '      缺失锚点: %s#%s (%s)\n' "$candidate" "$fragment" "$label"
    reference_fail=1
  fi
}

while IFS= read -r html_file; do
  while IFS= read -r attribute; do
    value=$(printf '%s\n' "$attribute" | sed -E 's/^[^=]+="(.*)"$/\1/')
    validate_reference "$value" "$html_file" "HTML ${attribute%%=*}"
  done < <(grep -oE '(href|src)="[^"]*"' "$html_file" || true)

  while IFS= read -r meta_line; do
    value=$(printf '%s\n' "$meta_line" | grep -oE 'content="[^"]*"' | head -n 1)
    value=$(printf '%s\n' "$value" | sed -E 's/^content="(.*)"$/\1/')
    validate_reference "$value" "$html_file" "分享图 meta"
  done < <(grep -Ei '<meta[^>]+(property|name)="(og:image|twitter:image)"' "$html_file" || true)
done < <(find "$SITE_ROOT" -type f -name '*.html' -print)

for required_asset in assets/app.css assets/app.js assets/og-cover.png favicon.svg assets/apple-touch-icon.png; do
  [[ -f "$SITE_ROOT/$required_asset" ]] || { printf '      缺失核心资产: %s\n' "$required_asset"; reference_fail=1; }
done

if find "$SITE_ROOT" -type f -name '*.html' -print0 | xargs -0 grep -Ehi '<(script|img)[^>]+src="https?://|<link[^>]+rel="(stylesheet|icon|apple-touch-icon)"[^>]+href="https?://' >/dev/null; then
  printf '      发现外部运行时资源。\n'
  reference_fail=1
fi

[[ $reference_fail -eq 0 ]] && pass "同源 href/src、CSS/JS、分享图与图标引用完整且锚点有效" || fail "存在缺失、空白或外部运行时引用"

pdf_fail=0
for pdf in \
  assets/docs/agentsql-getting-started-v4.13.0.pdf \
  assets/docs/agentsql-user-guide-v4.13.0.pdf \
  assets/docs/agentsql-mcp-integrations-v4.13.0.pdf \
  assets/docs/agentsql-getting-started-en-v4.13.0.pdf \
  assets/docs/agentsql-user-guide-en-v4.13.0.pdf \
  assets/docs/agentsql-mcp-integrations-en-v4.13.0.pdf; do
  pdf_path="$SITE_ROOT/$pdf"
  if [[ ! -f $pdf_path ]]; then
    printf '      缺失 PDF: %s\n' "$pdf"
    pdf_fail=1
    continue
  fi
  if [[ $(head -c 5 "$pdf_path") != '%PDF-' ]]; then
    printf '      PDF 头无效: %s\n' "$pdf"
    pdf_fail=1
  fi
  if ! tail -c 4096 "$pdf_path" | grep -aq '%%EOF'; then
    printf '      PDF 尾无效: %s\n' "$pdf"
    pdf_fail=1
  fi
done
[[ $pdf_fail -eq 0 ]] && pass "六份中英文版本化 PDF 均存在且包含 %PDF- 头与 %%EOF 尾" || fail "PDF 缺失或最小完整性检查失败"

printf '\nSUMMARY  PASS=%d  FAIL=%d\n' "$pass_count" "$fail_count"
[[ $fail_count -eq 0 ]]
