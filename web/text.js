// What an agent writes is Markdown, and some tools wrap it in tags such as <summary>. The panel
// shows it as plain text, so the marks that would only be noise are taken out. Code stays as it is.
const WRAPPERS = /<\/?(?:summary|analysis|result|answer|response|final_answer)>[ \t]*\n?/gi;

function prose(s) {
  return s
    .replace(WRAPPERS, '')
    .replace(/^[ \t]{0,3}#{1,6}[ \t]+/gm, '')
    .replace(/\[([^\]\n]+)\]\((?:https?:\/\/|\/|#)[^)\s]*\)/g, '$1')
    // Not globs such as **/web/**, nor powers such as 2**3.
    .replace(/(^|[^\w/*])\*\*(?=[^\s*/])([^\n]*?[^\s*/])\*\*(?![\w/*])/gm, '$1$2');
}

// Versions before 1.1 kept the envelope of tags of a message sent by another session, usually cut
// before the message itself: nothing in it is worth showing.
export const isEnvelope = (text) => /^\s*<(?:relay from|wake reason)="/.test(text || '');

export function plain(text) {
  // Odd pieces are code: a fenced block (also one cut short) or `inline`.
  return String(text || '').split(/(```[\s\S]*?(?:```|$)|`[^`\n]+`)/).map((part, i) => {
    if (i % 2 === 0) return prose(part);
    return part.startsWith('```') ? part.replace(/^```[^\n]*\n?/, '').replace(/\n?```$/, '') : part.slice(1, -1);
  }).join('').trim();
}
