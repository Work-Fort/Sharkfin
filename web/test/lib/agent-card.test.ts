// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { agentCardMediaIds, parseAgentCard } from '../../src/lib/agent-card';

const msg = (extra = {}) => ({ version: '1.0', createSurface: { surfaceId: 'main', components: [{ id: 'root', component: 'Image', url: 'attachment:att_1' }], ...extra } });

describe('parseAgentCard', () => {
  it('reads a_card stored under a2ui_card', () => {
    expect(parseAgentCard({ a2ui_card: { surfaceId: 'main', messages: [msg()] } })?.surfaceId).toBe('main');
  });
  it('ignores our own question keys, so a question is never a custom card', () => {
    expect(parseAgentCard({ a2ui: [msg()], a2ui_prompt: { kind: 'question' } })).toBeNull();
  });
  it('refuses anything but one v1.0 createSurface', () => {
    expect(parseAgentCard({ a2ui_card: { surfaceId: 'main', messages: [] } })).toBeNull();
    expect(parseAgentCard({ a2ui_card: { surfaceId: 'main', messages: [{ version: 'v0.9', createSurface: {} }] } })).toBeNull();
    expect(parseAgentCard({ a2ui_card: 'x' })).toBeNull();
    expect(parseAgentCard(undefined)).toBeNull();
  });
  it('lists the attachments a card shows', () => {
    const card = parseAgentCard({ a2ui_card: { surfaceId: 'main', messages: [msg()] } });
    expect([...agentCardMediaIds(card)]).toEqual(['att_1']);
  });
});
