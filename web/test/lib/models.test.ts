// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { formatBytes, modelFormat, modelFormatByName, posterUrl } from '../../src/lib/models';

describe('models', () => {
  it('goes by the type the server gave, not by the name', () => {
    const format = (contentType: string) => modelFormat({ contentType });
    expect(['model/stl', 'model/3mf', 'model/obj', 'MODEL/STEP; x=y'].map(format)).toEqual(['stl', '3mf', 'obj', 'step']);
    expect(['application/zip', 'application/octet-stream', 'model/gltf-binary', ''].map(format)).toEqual([null, null, null, null]);
  });

  it('tells which files to draw a picture of by their names', () => {
    expect(['a.STL', 'a.3mf', 'a.obj', 'a.step', 'a.stp'].map(modelFormatByName)).toEqual(['stl', '3mf', 'obj', 'step', 'step']);
    expect(['a.png', 'stl', 'a.stl.zip'].map(modelFormatByName)).toEqual([null, null, null]);
  });

  it('finds the picture beside the file, under any prefix', () => {
    expect(posterUrl('/media/att_1?exp=1&disp=attachment&sig=x')).toBe('/media/att_1/poster?exp=1&disp=attachment&sig=x');
    expect(posterUrl('https://h/forts/a/media/att_1?exp=1')).toBe('https://h/forts/a/media/att_1/poster?exp=1');
  });

  it('writes sizes', () => {
    expect([684, 1500, 2_500_000, 123_400_000].map(formatBytes)).toEqual(['684 B', '1.5 KB', '2.5 MB', '123 MB']);
  });
});
