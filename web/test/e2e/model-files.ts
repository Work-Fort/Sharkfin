// Small 3D models. The meshes are made here; the STEP part comes from a CAD kernel, as people's files do.
import { readFileSync } from 'fs';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import { crc32 } from 'zlib';

type Point = [number, number, number];
type Triangle = [Point, Point, Point];

function box([x, y, z]: Point, [w, d, h]: Point): Triangle[] {
  const p = (i: number): Point => [x + (i & 1 ? w : 0), y + (i & 2 ? d : 0), z + (i & 4 ? h : 0)];
  const quads = [[0, 2, 3, 1], [4, 5, 7, 6], [0, 1, 5, 4], [2, 6, 7, 3], [0, 4, 6, 2], [1, 3, 7, 5]] as const;
  return quads.flatMap(([a, b, c, d]): Triangle[] => [[p(a), p(b), p(c)], [p(a), p(c), p(d)]]);
}

/** An angle bracket, as a binary STL. */
export function modelStl(): Buffer {
  return stl([...box([0, 0, 0], [40, 24, 4]), ...box([0, 0, 4], [4, 24, 26]), ...box([4, 10, 4], [16, 4, 12])]);
}

/** A phone stand whose front lip is `lip` mm high, as a binary STL. */
export function modelStand(lip: number): Buffer {
  const lean = ([x, y, z]: Point): Point => [x, y + 0.35 * (z - 6), z];
  const back = box([0, 34, 6], [60, 6, 84]).map((t) => t.map(lean) as Triangle);
  return stl([...box([0, 0, 0], [60, 70, 6]), ...box([0, 0, 6], [60, 6, lip]), ...back]);
}

function stl(triangles: Triangle[]): Buffer {
  const out = Buffer.alloc(84 + 50 * triangles.length);
  out.write('bracket');
  out.writeUInt32LE(triangles.length, 80);
  triangles.forEach((t, i) => t.flat().forEach((v, j) => out.writeFloatLE(v, 84 + 50 * i + 12 + 4 * j)));
  return out;
}

/** A wedge, as an OBJ. */
export function modelObj(): Buffer {
  return Buffer.from(
    'o Wedge\nv 0 0 0\nv 30 0 0\nv 30 20 0\nv 0 20 0\nv 0 0 15\nv 0 20 15\nf 4 3 2 1\nf 1 2 5\nf 3 4 6\nf 2 3 6 5\nf 1 5 6 4\n',
  );
}

/** A flange of 60 × 40 × 30 mm with a bore and four holes, as Open CASCADE writes a STEP file (AP214, one solid). */
export function modelStep(): Buffer {
  return readFileSync(join(dirname(fileURLToPath(import.meta.url)), 'fixtures', 'flange.step'));
}

/** The flange with the surface of its boss missing: the rest of it can be read. */
export function modelStepIncomplete(): Buffer {
  const text = modelStep().toString();
  const broken = text.replace("CYLINDRICAL_SURFACE('',#420,14.)", "CYLINDRICAL_SURFACE('',#99999,14.)");
  if (broken === text) throw new Error('the flange has no such surface');
  return Buffer.from(broken);
}

/** The whole flange, with a solid left over from its construction: an open shell that no shape of the part uses. */
export function modelStepConstruction(): Buffer {
  const text = modelStep().toString();
  const left = "#2000 = MANIFOLD_SOLID_BREP('Tool',#2001);\n#2001 = CLOSED_SHELL('',(#17,#137));\n";
  const whole = text.replace(/ENDSEC;\s*END-ISO-10303-21;\s*$/, (end) => left + end);
  if (whole === text) throw new Error('the flange has no end');
  return Buffer.from(whole);
}

/** A ZIP archive whose files are stored as they are. */
function zip(files: [string, string][]): Buffer {
  const local: Buffer[] = [];
  const directory: Buffer[] = [];
  let offset = 0;
  for (const [name, text] of files) {
    const data = Buffer.from(text);
    const common = Buffer.alloc(26);
    common.writeUInt16LE(20, 0);
    common.writeUInt32LE(crc32(data), 10);
    common.writeUInt32LE(data.length, 14);
    common.writeUInt32LE(data.length, 18);
    common.writeUInt16LE(name.length, 22);
    const entry = Buffer.concat([Buffer.from('PK\x03\x04'), common, Buffer.from(name), data]);
    const rest = Buffer.alloc(14);
    rest.writeUInt32LE(offset, 10);
    directory.push(Buffer.concat([Buffer.from('PK\x01\x02'), Buffer.from([20, 0]), common, rest, Buffer.from(name)]));
    local.push(entry);
    offset += entry.length;
  }
  const dir = Buffer.concat(directory);
  const end = Buffer.alloc(18);
  end.writeUInt16LE(files.length, 4);
  end.writeUInt16LE(files.length, 6);
  end.writeUInt32LE(dir.length, 8);
  end.writeUInt32LE(offset, 12);
  return Buffer.concat([...local, dir, Buffer.from('PK\x05\x06'), end]);
}

/** A plate with a post, as a 3MF. */
export function model3mf(): Buffer {
  const triangles = [...box([0, 0, 0], [40, 30, 3]), ...box([15, 10, 3], [10, 10, 14])];
  const vertices = triangles.flat().map(([x, y, z]) => `<vertex x="${x}" y="${y}" z="${z}"/>`);
  const faces = triangles.map((_, i) => `<triangle v1="${3 * i}" v2="${3 * i + 1}" v3="${3 * i + 2}"/>`);
  return zip([
    [
      '[Content_Types].xml',
      '<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="model" ContentType="application/vnd.ms-package.3dmanufacturing-3dmodel+xml"/></Types>',
    ],
    [
      '_rels/.rels',
      '<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Target="/3D/3dmodel.model" Id="rel0" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>',
    ],
    [
      '3D/3dmodel.model',
      `<?xml version="1.0" encoding="UTF-8"?><model unit="millimeter" xml:lang="en-US" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02"><resources><object id="1" type="model"><mesh><vertices>${vertices.join('')}</vertices><triangles>${faces.join('')}</triangles></mesh></object></resources><build><item objectid="1"/></build></model>`,
    ],
  ]);
}
