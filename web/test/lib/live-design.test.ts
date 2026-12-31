// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { LiveDesignSession } from '@workfort/sharkfin-client';
import {
  announcedDesign, cardSubtitle, designIcon, designStatus, designView, fileFromHeaders, fitAbove, menuSubtitle, sortDesigns, supersedesDesign,
} from '../../src/lib/live-design';

export const design = (over: Partial<LiveDesignSession> = {}): LiveDesignSession => ({
  id: 'ld_1', channelId: 'c-1', channel: 'stand', ownerIdentityId: 'o', owner: 'cad-agent', ownerType: 'agent', title: 'Phone stand',
  kind: 'artifact', status: 'live', revision: 2, messageId: 1, startedAt: '2026-12-31T09:00:00Z', updatedAt: '2026-12-31T09:05:00Z',
  attachmentId: 'att_2', ...over,
});

describe('fitAbove', () => {
  const from = { position: { x: 0, y: -100, z: 0 }, target: { x: 0, y: 0, z: 0 }, up: { x: 0, y: 0, z: 1 }, fov: 30 };
  const tan = Math.tan(Math.PI / 12);
  for (const [width, height] of [[390, 387], [390, 755], [700, 800], [900, 300]] as const) {
    it(`keeps the bottom of a ${width} x ${height} view free`, () => {
      const c = fitAbove(from, { x: 5, y: 0, z: 10 }, 50, width, height, 48);
      const distance = c.target.y - c.position.y;
      expect(c).toMatchObject({ up: from.up, fov: 30, target: { x: 5, y: 0 } });
      // The sphere's lowest edge on the screen, from the middle of the view down.
      const middle = Math.atan((c.target.z - 10) / distance);
      const edge = Math.tan(Math.asin(50 / Math.hypot(distance, c.target.z - 10)) + middle);
      expect(height / 2 - (edge / tan) * (height / 2)).toBeGreaterThanOrEqual(48);
    });
  }
});

describe('live designs', () => {
  it('never goes back to an older revision or from ended to live', () => {
    const now = design();
    expect(supersedesDesign(design({ revision: 1, updatedAt: '2026-12-31T10:00:00Z' }), now)).toBe(false);
    expect(supersedesDesign(design({ revision: 3 }), now)).toBe(true);
    const ended = design({ status: 'ended' });
    expect(supersedesDesign(ended, now)).toBe(true);
    expect(supersedesDesign(design({ revision: 9 }), ended)).toBe(false);
  });

  it('sorts live ones first, the newest first in each group', () => {
    const list = [
      design({ id: 'old-ended', status: 'ended', startedAt: '2026-12-31T07:00:00Z' }),
      design({ id: 'old-live', startedAt: '2026-12-31T08:00:00Z', updatedAt: '2026-12-31T12:00:00Z' }),
      design({ id: 'new-ended', status: 'ended', startedAt: '2026-12-31T11:00:00Z' }),
      design({ id: 'new-live', startedAt: '2026-12-31T10:00:00Z' }),
    ];
    expect(sortDesigns(list).map((d) => d.id)).toEqual(['new-live', 'old-live', 'new-ended', 'old-ended']);
  });

  it('says live only with a connection', () => {
    expect(designStatus(design(), true)).toBe('Live');
    expect(designStatus(design(), false)).toBe('Disconnected');
    expect(designStatus(design({ status: 'ended' }), false)).toBe('Ended');
    expect(cardSubtitle(design(), true)).toBe('Live design by cad-agent');
    expect(menuSubtitle(design(), true)).toBe('Live, by cad-agent');
    expect(menuSubtitle(design(), false)).toBe('Disconnected');
    expect(cardSubtitle(design({ status: 'ended', endedAt: '2026-12-31T09:40:00Z' }), true)).toMatch(/^Ended at \d/);
  });

  it('tells files apart by type and name', () => {
    const file = (contentType: string, filename: string) => ({ contentType, filename });
    expect(designView(file('model/stl', 'a.stl'))).toEqual({ as: 'model', format: 'stl' });
    expect(designView(file('application/octet-stream', 'a.glb'))).toEqual({ as: 'model', format: 'glb' });
    expect(designView(file('image/png', 'a.png'))).toEqual({ as: 'image' });
    expect(designView(file('application/octet-stream', 'a.svg'))).toEqual({ as: 'image' });
    expect(designView(file('application/octet-stream', 'a.html'))).toEqual({ as: 'page' });
    expect(designView(file('application/pdf', 'a.pdf'))).toBeNull();
    expect(designIcon({ kind: 'cad_live' }, undefined)).toBe('board');
    expect(designIcon({ kind: 'web_preview' }, undefined)).toBe('page');
    expect(designIcon({ kind: 'artifact' }, file('image/png', 'a.png'))).toBe('image');
    expect(designIcon({ kind: 'artifact' }, undefined)).toBe('model');
  });

  it('reads the name of a file from its headers', () => {
    const headers = new Headers({ 'Content-Type': 'model/stl', 'Content-Disposition': `attachment; filename="st_nd.stl"; filename*=UTF-8''st%C3%A4nd.stl` });
    expect(fileFromHeaders(headers)).toEqual({ contentType: 'model/stl', filename: 'ständ.stl' });
    expect(fileFromHeaders(new Headers())).toEqual({ contentType: '', filename: '' });
  });

  it('takes the design only from a proper reference', () => {
    expect(announcedDesign({ live_design: { session_id: 'ld_1' } })).toBe('ld_1');
    expect(announcedDesign({ live_design: 'ld_1' })).toBeNull();
    expect(announcedDesign(undefined)).toBeNull();
  });
});
