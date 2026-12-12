// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import '../styles/chat.css';
import { initApp, getStores, connectionState, disconnected, loading } from '../stores';
import { useIdleDetection } from '../lib/hooks';
import { getClient } from '../client';
import { ChannelHeader } from './channel-header';
import { MessageArea } from './message-area';
import { TypingIndicator } from './typing-indicator';
import { InputBar } from './input-bar';
import { InviteDialog } from './invite-dialog';
import { RenameChannelDialog } from './rename-channel-dialog';

interface SharkfinChatProps {
  connected: boolean;
}

export function SharkfinChat(props: SharkfinChatProps) {
  const [initFailed, setInitFailed] = createSignal(false);
  let stopIdle: (() => void) | undefined;

  function startIdleDetection() {
    stopIdle?.();
    const client = getClient();
    stopIdle = useIdleDetection({
      onActive: () => client.setState('active').catch(() => {}),
      onIdle: () => client.setState('idle').catch(() => {}),
    }).dispose;
  }

  onCleanup(() => stopIdle?.());

  onMount(async () => {
    try {
      await initApp();
      startIdleDetection();
    } catch {
      setInitFailed(true);
    }
  });

  // Retry when connected flips to true after auth failure.
  createEffect(() => {
    if (props.connected && initFailed()) {
      setInitFailed(false);
      initApp()
        .then(() => {
          startIdleDetection();
        })
        .catch(() => setInitFailed(true));
    }
  });

  return (
    <div class="sf-main">
      <Show when={initFailed()}>
        <void-banner color="info">
          <void-banner-description>Sign in to use Chat</void-banner-description>
        </void-banner>
      </Show>
      <Show when={!initFailed() && loading()}>
        <div class="sf-loading">
          <void-stack gap="inside">
            <void-skeleton shape="text" />
            <void-skeleton shape="rectangular" />
            <void-skeleton shape="text" />
          </void-stack>
        </div>
      </Show>
      <Show when={!initFailed() && !loading() && connectionState() !== 'connecting'}>
        <Show when={disconnected()}>
          <void-banner color="warning">
            <void-banner-description>Connection lost. Reconnecting…</void-banner-description>
          </void-banner>
        </Show>
        <ChatContent />
      </Show>
    </div>
  );
}

function ChatContent() {
  const stores = getStores();
  const { channels, messages, users, permissions } = stores;
  const readCursors = () =>
    (stores as { readCursors?: { cursors: () => import('@workfort/sharkfin-client').ReadCursor[] } }).readCursors?.cursors() ?? [];
  const [inviteOpen, setInviteOpen] = createSignal(false);
  const [renameOpen, setRenameOpen] = createSignal(false);
  const [sendError, setSendError] = createSignal('');
  const initialQueryChannel =
    typeof window !== 'undefined'
      ? new URLSearchParams(window.location.search).get('channel')?.replace(/^#/, '').trim() ?? ''
      : '';
  const [pendingChannelRef, setPendingChannelRef] = createSignal(initialQueryChannel);

  const resolveChannelRef = (ref: string): string | null => {
    const norm = ref.replace(/^#/, '').trim();
    if (!norm) return null;
    const ch = channels.channels().find((c) => c.uuid === norm || c.name === norm);
    if (ch) return ch.name;
    const dm = channels.dms().find((d) => d.channel === norm);
    return dm ? dm.channel : null;
  };

  onMount(() => {
    if (typeof window === 'undefined') return;
    const onOpenChannel = (e: Event) => {
      const ref = (e as CustomEvent<{ channel?: string }>).detail?.channel;
      if (!ref) return;
      const resolved = resolveChannelRef(ref);
      if (resolved) {
        setPendingChannelRef('');
        channels.setActiveChannel(resolved);
      } else {
        setPendingChannelRef(ref.replace(/^#/, '').trim());
      }
    };
    window.addEventListener('workfort:open-channel', onOpenChannel);
    onCleanup(() => window.removeEventListener('workfort:open-channel', onOpenChannel));
  });

  createEffect(() => {
    void channels.activeChannel();
    setSendError('');
  });

  createEffect(() => {
    const chs = channels.channels();
    const pending = pendingChannelRef();
    if (pending) {
      const resolved = resolveChannelRef(pending);
      if (resolved) {
        setPendingChannelRef('');
        channels.setActiveChannel(resolved);
        return;
      }
    }
    if (chs.length > 0 && !channels.activeChannel()) {
      const joined = chs.find(c => c.member);
      channels.setActiveChannel((joined ?? chs[0]).name);
    }
  });

  const activeChannelObj = () => channels.channels().find(c => c.name === channels.activeChannel());
  const isActiveDM = createMemo(() => channels.dms().some((d) => d.channel === channels.activeChannel()));
  const knownUsers = createMemo(() => new Set(users.users().map((u) => u.username)));
  const knownChannels = createMemo(() => new Set(channels.channels().map((c) => c.name)));
  const canHistory = createMemo(() => permissions.can('history'));
  const canSend = createMemo(() => permissions.can('send_message'));
  const canJoin = createMemo(() => permissions.can('join_channel'));
  const [joining, setJoining] = createSignal(false);

  async function handleJoin() {
    const ch = channels.activeChannel();
    if (!ch || joining()) return;
    setJoining(true);
    try {
      const client = getClient();
      await client.joinChannel(ch);
      const chs = await client.channels();
      channels.setChannels?.(chs);
      client.markRead(ch).catch(() => {});
    } catch {
      // Non-fatal — banner remains available to retry.
    } finally {
      setJoining(false);
    }
  }

  async function handleInvite(channel: string, username: string) {
    setInviteOpen(false);
    await getClient().inviteToChannel(channel, username);
  }

  async function handleRename(newName: string) {
    const oldName = channels.activeChannel();
    const uuid = activeChannelObj()?.uuid;
    const ref = uuid || oldName;
    if (!ref) return;
    await getClient().renameChannel(ref, newName);
    channels.setChannels?.((prev) =>
      prev.map((ch) =>
        (uuid && ch.uuid === uuid) || ch.name === oldName ? { ...ch, name: newName } : ch,
      ),
    );
    if (channels.activeChannel() === oldName) {
      channels.setActiveChannel(newName);
    }
    setRenameOpen(false);
  }

  async function handleSend(body: string) {
    setSendError('');
    try {
      await messages.sendMessage(body);
    } catch {
      setSendError('Message could not be sent. Please check your connection and try again.');
    }
  }

  return (
    <>
      <Show
        when={channels.activeChannel()}
        fallback={
          <div class="sf-messages sf-messages--center">
            <void-empty>
              <h3>No channels yet</h3>
              <p>Create one with the + button in the sidebar.</p>
            </void-empty>
          </div>
        }
      >
        <ChannelHeader
          name={channels.activeChannel()}
          isPublic={activeChannelObj()?.public ?? true}
          isDM={isActiveDM()}
          onInvite={() => setInviteOpen(true)}
          onRename={() => setRenameOpen(true)}
          can={permissions.can}
        />
        <Show
          when={canHistory()}
          fallback={
            <div class="sf-messages sf-messages--center sf-muted">
              You don't have permission to view message history.
            </div>
          }
        >
          <MessageArea
            messages={messages.messages()}
            knownUsers={knownUsers()}
            knownChannels={knownChannels()}
            onSelectChannel={(ch) => channels.setActiveChannel(ch)}
            readCursors={readCursors()}
          />
        </Show>
        <TypingIndicator typingUsers={[]} />
        <Show
          when={canSend() && activeChannelObj()?.member}
          fallback={
            <Show
              when={activeChannelObj()?.member === false}
              fallback={
                <div class="sf-typing sf-muted">
                  You don't have permission to send messages.
                </div>
              }
            >
              <div class="sf-join-bar">
                <span class="sf-muted">You're previewing #{channels.activeChannel()}.</span>
                <void-spacer />
                <Show when={canJoin()}>
                  <void-button
                    variant="filled"
                    size="sm"
                    disabled={joining() || undefined}
                    on:void-click={() => void handleJoin()}
                  >
                    {joining() ? 'Joining…' : 'Join channel'}
                  </void-button>
                </Show>
              </div>
            </Show>
          }
        >
          <Show when={sendError()}>
            <void-alert class="sf-send-error" color="error">
              <void-alert-description>{sendError()}</void-alert-description>
              <void-alert-close>
                <button type="button" aria-label="Dismiss" on:click={() => setSendError('')}>×</button>
              </void-alert-close>
            </void-alert>
          </Show>
          <InputBar
            channel={channels.activeChannel()}
            onSend={(body) => void handleSend(body)}
            users={users.users()}
            channels={channels.channels()}
          />
        </Show>
        <InviteDialog
          channel={channels.activeChannel()}
          users={users.users()}
          open={inviteOpen()}
          onInvite={handleInvite}
          onClose={() => setInviteOpen(false)}
        />
        <RenameChannelDialog
          open={renameOpen()}
          channel={channels.activeChannel()}
          uuid={activeChannelObj()?.uuid}
          onRename={handleRename}
          onClose={() => setRenameOpen(false)}
        />
      </Show>
    </>
  );
}
