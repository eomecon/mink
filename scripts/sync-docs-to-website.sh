#!/bin/bash
# SPDX-License-Identifier: MIT
# AI-Generated: true
# Fill the website's docs collection from the docs in this repo.
#
# Simplified Chinese is the source; docs/en/<section>/<name>.md holds the English translation of
# the same page. Both go to the site as one file per language sharing a page name, so a page that
# has no translation yet falls back to Chinese with a visible notice instead of 404.
#
# The docs are written and reviewed here; the site only renders them, so its content directory is
# generated, never hand-edited:
#
#   ./scripts/sync-docs-to-website.sh ../website      # writes src/content/docs/mink/*.md
#
# Title comes from the first H1, description from the first paragraph, order from the table below
# — that keeps the markdown free of frontmatter we would have to maintain twice.

set -euo pipefail

DEST_ROOT="${1:?usage: $0 <path-to-website-repo>}"
SRC_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$DEST_ROOT/src/content/docs/mink"
[ -d "$DEST_ROOT/src" ] || { echo "Error: $DEST_ROOT does not look like the website repo" >&2; exit 1; }

mkdir -p "$OUT"
python3 - "$OUT" "$SRC_ROOT/docs" <<'PY'
import json, pathlib, re, sys

out = pathlib.Path(sys.argv[1])
docs = pathlib.Path(sys.argv[2])

# 站点发布哪几篇：源文件 → 栏目与排序（顺序也是侧栏顺序）
PLAN = [
    ("guide", "install", "guide-install", 1),
    ("guide", "examples", "guide-examples", 2),
    ("guide", "real-output", "guide-real-output", 3),
    ("design", "matrix", "design-matrix", 4),
    ("design", "output-contract", "design-output-contract", 5),
    ("design", "execution", "design-execution", 6),
    ("design", "datasource", "design-datasource", 7),
    ("design", "credentials", "design-credentials", 8),
    ("design", "ssh-tunnel", "design-ssh-tunnel", 9),
    ("dev", "library", "dev-library", 10),
    ("dev", "out-of-scope", "dev-out-of-scope", 11),
    ("dev", "development", "dev-development", 12),
    ("dev", "release", "dev-release", 13),
]

# 源文件相对路径 → slug，用来把文档之间的相对链接改成站点地址
SLUGS = {f"{section}/{name}.md": slug for section, name, slug, _ in PLAN}
SITE = "https://eomecon.com"
REPO = "https://github.com/eomecon/mink/blob/main"


def rewrite_links(text, src_rel, lang):
    """文档之间的相对链接改成站点地址；仓库里其他文件改成 GitHub 地址。

    源文件在 docs/<section>/ 下，英文版在 docs/en/<section>/ —— 都按中文版的位置解析，
    否则英文版多一层目录，../../ 会指到 docs/ 里去。
    """
    base = (docs / src_rel).parent
    repo_root = docs.parent

    def repl(match):
        target = match.group(1)
        if target.startswith(("http://", "https://", "#", "mailto:")):
            return match.group(0)
        path, _, anchor = target.partition("#")
        resolved = (base / path).resolve()
        suffix = f"#{anchor}" if anchor else ""
        try:
            rel = resolved.relative_to(docs.resolve()).as_posix()
        except ValueError:
            pass
        else:
            slug = SLUGS.get(rel)
            if slug:
                return f"]({SITE}/{lang}/docs/mink/{slug}{suffix})"
            return f"]({REPO}/docs/{rel}{suffix})"
        # 仓库里文档以外的文件（config/example.json、.github/release.yml、AGENTS.md…）
        try:
            rel_repo = resolved.relative_to(repo_root.resolve()).as_posix()
        except ValueError:
            return match.group(0)
        return f"]({REPO}/{rel_repo}{suffix})"

    return re.sub(r"\]\(([^)\s]+)\)", repl, text)


def first_heading(text):
    for line in text.split("\n"):
        if line.startswith("# "):
            return line[2:].strip()
    return ""


def first_paragraph(text):
    body = re.sub(r"^# .*\n", "", text, count=1)
    for block in body.split("\n\n"):
        b = block.strip()
        if not b or b.startswith(("#", "|", "```", ">", "-", "*")) or re.match(r"^\d+\.", b):
            continue
        b = re.sub(r"\[([^\]]+)\]\([^)]+\)", r"\1", b)
        b = re.sub(r"[`*_]", "", b).replace("\n", " ")
        return b[:160]
    return ""


count = {"zh": 0, "en": 0}
missing = []
for section, name, slug, order in PLAN:
    src_rel = f"{section}/{name}.md"
    for lang, root in (("zh", docs), ("en", docs / "en")):
        # 英文版只在 docs/en/<section>/<name>.md 存在时发布，缺失就交给站点回退
        path = root / src_rel
        if not path.exists():
            if lang == "en":
                missing.append(src_rel)
            continue
        text = rewrite_links(path.read_text(), src_rel, lang)
        title = first_heading(text) or name
        # 标题由页面渲染（<h1>），正文里的一级标题要去掉，否则页面上会出现两行标题
        body = re.sub(r"\A#[ \t]+[^\n]*\n+", "", text, count=1)
        front = "\n".join([
            "---",
            f"title: {json.dumps(title, ensure_ascii=False)}",
            f"description: {json.dumps(first_paragraph(text) or title, ensure_ascii=False)}",
            f"page: {slug}",
            f"section: {section}",
            f"order: {order}",
            f"lang: {lang}",
            "---",
            "",
        ])
        # 简体是 <slug>.md，其他语言加 -<lang> 后缀：glob loader 会把 .en 当语言剥离，
        # 那样两种语言的 slug 会撞车，条目被丢掉
        filename = f"{slug}.md" if lang == "zh" else f"{slug}-{lang}.md"
        (out / filename).write_text(front + body)
        count[lang] += 1

print(f"wrote {count['zh']} zh + {count['en']} en doc(s) to {out}")
if missing:
    print("no English translation yet (site shows Chinese with a notice): " + ", ".join(missing))
PY
