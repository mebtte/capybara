import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import python from "highlight.js/lib/languages/python";
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { Interpreter } from "../api/tasks";

hljs.registerLanguage("bash", bash);
hljs.registerLanguage("python", python);

interface Props {
  code: string;
  interpreter: Interpreter;
  change: (code: string) => void;
}

export function Code({ code, interpreter, change }: Props) {
  const gutter = useRef<HTMLPreElement>(null);
  const paint = useRef<HTMLPreElement>(null);
  const area = useRef<HTMLTextAreaElement>(null);
  const [composing, setComposing] = useState(false);
  const plain = composing || code.length > 65536;
  // 仅显示高亮库转义后的 HTML. 输入法组合期间由浏览器原生绘制, 始终保存 textarea 原文.
  const language = interpreter === "python3" ? "python" : "bash";
  const html = useMemo(() => plain ? "" : hljs.highlight(code, { language, ignoreIllegals: true }).value,
    [code, language, plain]);
  const count = code.split("\n").length;
  const lines = useMemo(() => Array.from({ length: count }, (_, i) => i + 1).join("\n"), [count]);
  function align() {
    if (!area.current || !paint.current || !gutter.current) return;
    const { scrollTop, scrollLeft } = area.current;
    gutter.current.style.transform = `translateY(${-scrollTop}px)`;
    paint.current.style.transform = `translate(${-scrollLeft}px, ${-scrollTop}px)`;
  }
  useLayoutEffect(align, [code, html]);
  return (
    <div className="task-code" data-plain={plain}>
      <pre className="task-gutter" aria-hidden="true" ref={gutter}>{lines}</pre>
      <div className="task-source">
        <pre aria-hidden="true" ref={paint} dangerouslySetInnerHTML={{ __html: html }} />
        <textarea id="task-code" value={code} ref={area} wrap="off" spellCheck={false} autoComplete="off"
          placeholder="在这里编写脚本" autoCapitalize="off" autoCorrect="off" onScroll={align}
          onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)}
          onChange={event => change(event.currentTarget.value)}
          onKeyDown={event => {
            // Shift+Tab 保留键盘离开编辑器的路径.
            if (composing || event.key !== "Tab" || event.shiftKey || event.metaKey || event.ctrlKey || event.altKey) return;
            event.preventDefault();
            const target = event.currentTarget;
            target.setRangeText(interpreter === "python3" ? "    " : "\t", target.selectionStart, target.selectionEnd, "end");
            change(target.value);
          }} />
      </div>
    </div>
  );
}
