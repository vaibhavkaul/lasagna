import { Fragment, h } from 'preact';
import { enc, wpath } from './common';
import { isLoopbackURL, localChatLinks, remoteLoopbackHint } from './logic';

export type ChatArtifact = { id: string; name: string; content_type: string; size: number };

const imageFormats = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp']);
const size = (bytes: number) =>
  bytes < 1024 ? bytes + ' B' : bytes < 1024 ** 2 ? Math.round(bytes / 1024) + ' KB' : (bytes / 1024 ** 2).toFixed(1) + ' MB';

export function ChatArtifacts({ work, artifacts }: { work?: string; artifacts?: ChatArtifact[] }) {
  if (!work || !artifacts?.length) return null;
  return <ul class="chat-artifacts" aria-label="Artifacts">
    {artifacts.map(artifact => {
      const href = wpath(work) + '/artifacts/' + enc(artifact.id);
      const image = imageFormats.has(artifact.content_type);
      return <li key={artifact.id} class="surface">
        {image && <img src={href} alt={artifact.name} loading="lazy" decoding="async" />}
        <div class="artifact-file">
          <a href={href} download={artifact.name} aria-label={'Download ' + artifact.name}>{artifact.name}</a>
          <span class="muted small">{size(artifact.size)}</span>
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
