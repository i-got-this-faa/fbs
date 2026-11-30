// Heights in the original 16:9 composition, measured from the bottom of the frame.
type Profile = readonly (readonly [x: number, height: number])[];

// Keep this in sync with the cover framing in heroScene.frag.
const SCENE_ASPECT = 16 / 9;

const plasma: Profile = [
  [0, .842], [.084, .739], [.167, .654], [.227, .574], [.315, .474],
  [.389, .398], [.451, .343], [.498, .362], [.547, .438], [.606, .513],
  [.667, .608], [.718, .703], [.766, .745], [.82, .762], [.866, .813],
  [.92, .896], [.968, .963], [1, .988]
];

const farRidge: Profile = [
  [0, .432], [.047, .410], [.094, .387], [.136, .326], [.199, .257],
  [.263, .206], [.321, .172], [.382, .103], [.433, .062], [.476, .102],
  [.501, .067], [.527, .048], [.56, .098], [.587, .153], [.625, .236],
  [.657, .257], [.684, .266], [.713, .299], [.751, .334], [.787, .373],
  [.820, .444], [.85, .462], [.883, .445], [.915, .448], [.952, .489], [1, .59]
];

const nearRidge: Profile = [
  [0, .278], [.046, .229], [.098, .196], [.153, .137], [.192, .092],
  [.219, .111], [.262, .061], [.319, .043], [.383, .051], [.437, .031],
  [.496, .004], [.548, .019], [.593, .069], [.629, .102], [.67, .166],
  [.714, .179], [.756, .206], [.797, .24], [.84, .227], [.874, .244],
  [.926, .312], [.976, .386], [1, .403]
];

const plasmaHeat: Profile = [
  [0, .80], [.067, .92], [.145, .78], [.19, .91], [.25, .59], [.304, .74],
  [.351, .34], [.427, .12], [.498, .2], [.542, .75], [.606, .69],
  [.65, .43], [.702, .64], [.748, 1], [.788, .94], [.833, .56],
  [.878, .52], [.931, .9], [.969, 1], [1, .59]
];

export const SCENE_TEXTURE_SIZE = 256;
export const PROFILE_TEXTURE_WIDTH = 1024;

export function sampleSceneBands(viewportX: number, aspect: number) {
  const x = 1 + (viewportX - 1) * Math.min(aspect / SCENE_ASPECT, 1);
  const height = Math.min(SCENE_ASPECT / aspect, 1);
  const toViewport = (sceneY: number): number => 0.5 + (0.5 - sceneY) / height;
  return {
    ribbon: toViewport(sampleProfile(plasma, x)),
    crest: toViewport(sampleProfile(farRidge, x)),
    foreground: toViewport(sampleProfile(nearRidge, x))
  };
}

export function createSceneNoise(): Uint8Array<ArrayBuffer> {
  const noise = new Uint8Array(SCENE_TEXTURE_SIZE * SCENE_TEXTURE_SIZE * 4);
  // Independent channels let the shader sample several decorrelated fields per fetch.
  let seed = 0x3d3a2691;
  for (let i = 0; i < noise.length; i += 1) {
    seed ^= seed << 13;
    seed ^= seed >>> 17;
    seed ^= seed << 5;
    noise[i] = seed >>> 24;
  }
  return noise;
}

function sampleProfile(profile: Profile, x: number): number {
  const end = profile.findIndex(([position]) => x < position);
  const index = end < 0 ? profile.length - 2 : Math.max(0, end - 1);
  const [left, low] = profile[index];
  const [right, high] = profile[index + 1];
  const [before, previous] = profile[Math.max(index - 1, 0)];
  const [after, next] = profile[Math.min(index + 2, profile.length - 1)];
  const width = right - left;
  const t = (x - left) / width;
  const leftSlope = (high - previous) / (right - before);
  const rightSlope = (next - low) / (after - left);
  return low + (high - low) * t * t * (3 - 2 * t)
    + width * t * (1 - t) * ((1 - t) * leftSlope - t * rightSlope);
}

export function createSceneProfiles(): Uint8Array<ArrayBuffer> {
  const profiles = [plasma, farRidge, nearRidge, plasmaHeat];
  const pixels = new Uint8Array(PROFILE_TEXTURE_WIDTH * 2 * 4);
  for (const [channel, profile] of profiles.entries()) {
    const start = Math.floor(channel / 2) * PROFILE_TEXTURE_WIDTH * 4 + (channel % 2) * 2;
    for (let column = 0; column < PROFILE_TEXTURE_WIDTH; column += 1) {
      const value = Math.round(Math.min(1, Math.max(0, sampleProfile(profile, (column + .5) / PROFILE_TEXTURE_WIDTH))) * 65535);
      const offset = start + column * 4;
      pixels[offset] = value >> 8;
      pixels[offset + 1] = value & 255;
    }
  }
  return pixels;
}
