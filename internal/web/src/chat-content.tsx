import { Fragment, h } from 'preact';
import { useState } from 'preact/hooks';
import { enc, wpath } from './common';
import { isLoopbackURL, localChatLinks, remoteLoopbackHint } from './logic';

export type ChatArtifact = { id: string; revision?: number; title?: string; url?: string; name: string; content_type: string; size: number };
export type WorkAttachment = { n: number; name: string; path: string; size: number };
export type AttachmentWork = { id: string; folder?: string; node?: string; offline?: boolean; attachments?: WorkAttachment[] };

const attachmentPath = /^attachments\/\d+-[a-z0-9._-]+\.(?:png|jpe?g|gif|webp|pdf)$/i;
export const isAttachmentPath = (path: string) => attachmentPath.test(path);

function absoluteAttachmentPath(work: AttachmentWork, path: string) {
  return work.folder ? work.folder.replace(/\/$/, '') + '/' + path : path;
}

// Keep local paths usable even when the agent runs from a repo in the
// work folder. Remote agents receive their work-relative paths as before.
export function messageWithAttachments(work: AttachmentWork, text: string, paths: string[]) {
  if (!paths.length) return text;
  const references = paths.map(path => {
    const ref = work.node ? path : absoluteAttachmentPath(work, path);
    return /^\//.test(ref) || /\s/.test(ref) ? '`' + ref + '`' : ref;
  });
  return [text.trim(), ...references].filter(Boolean).join(' ');
}

// Recognize only whole references to known attachments. Absolute paths
// can contain spaces and older messages did not wrap them in backticks.
export function splitMessageAttachments(work: AttachmentWork, message: string) {
  const refs = new Map<string, WorkAttachment>();
  for (const attachment of work.attachments || []) {
    if (!isAttachmentPath(attachment.path)) continue;
    refs.set(attachment.path, attachment);
    refs.set(absoluteAttachmentPath(work, attachment.path), attachment);
  }
  if (!refs.size) return { text: message, attachments: [] };
  const escaped = [...refs.keys()].map(ref => ref.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|');
  const pattern = new RegExp('(^|\\s)(?:`(' + escaped + ')`|(' + escaped + '))(?=\\s|$)', 'g');
  const attachments: WorkAttachment[] = [];
  const text = message.replace(pattern, (_, _space, quoted, bare) => {
    attachments.push(refs.get(quoted || bare)!);
    return '';
  });
  return { text: attachments.length ? text.trim() : text, attachments };
}

function AttachmentPreview({ href, name, image, pdf }: { href?: string; name: string; image: boolean; pdf: boolean }) {
  const [failed, setFailed] = useState(false);
  if (href && image && !failed) return <a class="attachment-image" href={href} target="_blank" rel="noopener" title={name}>
    <img src={href} alt={name} loading="lazy" decoding="async" onError={() => setFailed(true)} />
  </a>;
  const label = <>{pdf && <b aria-hidden="true">PDF</b>}<span>{name}</span></>;
  return href ? <a class="attachment-file" href={href} download={name} title={name}>{label}</a> :
    <span class="attachment-file" title={name}>{label}</span>;
}

export function ChatAttachments({ work, paths, onRemove, disabled }: {
  work: AttachmentWork; paths: string[]; onRemove?: (index: number) => void; disabled?: boolean;
}) {
  if (!paths.length) return null;
  return <ul class={'chat-attachments' + (onRemove ? ' draft-attachments' : '')} aria-label="Attachments">
    {paths.map((path, index) => {
      const attachment = work.attachments?.find(item => item.path === path);
      const href = !work.offline && attachment && Number.isSafeInteger(attachment.n) && attachment.n > 0
        ? wpath(work.id) + '/attachments/' + attachment.n : undefined;
      const name = attachment?.name || path.split('/').pop() || 'Attachment';
      return <li key={path + ':' + index}>
        <AttachmentPreview key={href} href={href} name={name} image={/\.(png|jpe?g|gif|webp)$/i.test(path)} pdf={/\.pdf$/i.test(path)} />
        {onRemove && <button class="attachment-remove" type="button" disabled={disabled} aria-label={'Remove ' + name} title={'Remove ' + name}
          onClick={() => onRemove(index)}>×</button>}
      </li>;
    })}
  </ul>;
}

export function ChatAttachmentMessage({ work, message }: { work?: AttachmentWork; message: string }) {
  const { text, attachments } = work ? splitMessageAttachments(work, message) : { text: message, attachments: [] };
  return <>
    {work && attachments.length > 0 && <ChatAttachments work={work} paths={attachments.map(attachment => attachment.path)} />}
    {text && <div class="bubble">{text}</div>}
  </>;
}

const imageFormats = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp']);
const size = (bytes: number) =>
  bytes < 1024 ? bytes + ' B' : bytes < 1024 ** 2 ? Math.round(bytes / 1024) + ' KB' : (bytes / 1024 ** 2).toFixed(1) + ' MB';

export function ChatArtifacts({ work, artifacts }: { work?: string; artifacts?: ChatArtifact[] }) {
  if (!work || !artifacts?.length) return null;
  return <ul class="chat-artifacts" aria-label="Artifacts">
    {artifacts.map(artifact => {
      if (artifact.url !== undefined) {
        // Only the Mac client can verify a work's loopback listener.
        let url: URL;
        try { url = new URL(artifact.url); } catch { return null; }
        if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) return null;
        return <li key={artifact.id} class="surface">
          <div class="artifact-file">
            {isLoopbackURL(url.href)
              ? <span title={remoteLoopbackHint}>{url.href}</span>
              : <a href={url.href} target="_blank" rel="noopener noreferrer">{artifact.title || url.href}</a>}
            <span class="muted small">{isLoopbackURL(url.href) ? 'Open in Lasagna on Mac' : url.host}</span>
          </div>
        </li>;
      }
      const revision = artifact.revision;
      const saved = revision !== undefined && Number.isSafeInteger(revision) && revision > 0;
      const href = wpath(work) + '/artifacts/' + enc(artifact.id) + (saved ? '/versions/' + revision : '');
      const image = imageFormats.has(artifact.content_type);
      return <li key={href} class="surface">
        {image && <img src={href} alt={artifact.name} loading="lazy" decoding="async" />}
        <div class="artifact-file">
          <a href={href} download={artifact.name} aria-label={'Download ' + artifact.name}>{artifact.title || artifact.name}</a>
          <span class="muted small">{saved && `Version ${revision} · `}{size(artifact.size)}</span>
        </div>
      </li>;
    })}
  </ul>;
}

export function LocalLinks({ text, loopback = true }: { text: string; loopback?: boolean }) {
  return <>{localChatLinks(text).map((part, i) => {
    if (!part.href) return part.text;
    if (!loopback && isLoopbackURL(part.href)) return <span key={i} title={remoteLoopbackHint}>{part.text}</span>;
    return <a key={i} href={part.href} target="_blank" rel="noopener noreferrer">{part.text}</a>;
  })}</>;
}
