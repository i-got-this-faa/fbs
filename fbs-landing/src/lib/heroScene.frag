#version 300 es
precision highp float;

uniform sampler2D uNoise;
uniform sampler2D uProfiles;
uniform vec2 uRes;
uniform float uTime;
uniform float uScroll;

out vec4 fragColor;

const float ASPECT = 16.0 / 9.0;

float sq(float x) {
  return x * x;
}

vec4 noiseField(vec2 p) {
  vec2 cell = floor(p);
  vec2 f = fract(p);
  return textureLod(uNoise, (cell + 0.5 + f * f * (3.0 - 2.0 * f)) / 256.0, 0.0);
}

vec2 profilesAt(float x, float row) {
  vec4 encoded = textureLod(uProfiles, vec2(x, row), 0.0);
  const vec2 decode = vec2(65280.0, 255.0) / 65535.0;
  return vec2(dot(encoded.rg, decode), dot(encoded.ba, decode));
}

vec3 molten(float smoke, float fire, float core) {
  return smoke * vec3(0.44, 0.105, 0.022) +
    fire * vec3(1.88, 0.56, 0.045) + core * vec3(2.85, 1.82, 0.85);
}

// Evolving fluid noise: combines two sheared, differentially advected fields
// so plasma eddies continuously morph, curl, and dissolve instead of sliding rigidly.
vec4 fluidNoise(vec2 p, vec2 velA, vec2 velB, float t) {
  vec4 a = noiseField(p + velA * t);
  vec2 rotP = vec2(p.x * 0.866 - p.y * 0.5, p.x * 0.5 + p.y * 0.866) * 1.07 + vec2(31.7, 13.4);
  vec4 b = noiseField(rotP + velB * t);
  return mix(a, b, 0.46 + 0.14 * sin(t * 0.45 + a.a * 6.283));
}

// A warped set of partially overlapping sheets, viewed edge-on at the brightest folds.
vec3 plasmaSheets(vec2 flow, float time, float heat, float pixel) {
  float distance = flow.y;
  if (distance < -0.115 || distance > 0.19) return vec3(0.0);

  // Fluid velocity shear: hot core streams faster than the outer turbulent boundary
  float shear = 0.65 + 0.75 * exp2(-abs(distance) * 18.0);
  vec2 base = vec2(flow.x * 23.0, distance * 39.0);

  // Macro eddies: slow churning vortices that continuously morph and roll
  vec4 eddy = fluidNoise(
    vec2(base.x * 0.43, base.y * 0.62) + vec2(17.0, 29.0),
    vec2(-0.26 * shear, 0.09),
    vec2(-0.18, -0.14),
    time
  );

  // Mid-scale billows: faster sheared folding driven by the macro curl
  vec4 fold = fluidNoise(
    base * vec2(0.91, 1.4) + (eddy.rg - 0.5) * 2.5,
    vec2(-0.62 * shear, -0.11),
    vec2(-0.44 * shear, 0.19),
    time
  );

  vec2 warp = vec2(base.x + (fold.b - 0.5) * 1.95, base.y);
  warp.y += (eddy.r - 0.5) * 2.0 + (fold.g - 0.5) * 0.95;

  // Fine ionized strands & hot threads: race rapidly along the sheared curl field
  vec4 strands = fluidNoise(
    warp * vec2(1.6, 3.5),
    vec2(-1.18 * shear, 0.24),
    vec2(-0.88 * shear, -0.22),
    time
  );
  vec4 threads = fluidNoise(
    warp * vec2(3.8, 12.0) + (strands.gr - 0.5) * 1.9,
    vec2(-1.85 * shear, -0.35),
    vec2(-1.35 * shear, 0.31),
    time
  );

  float density = fold.r * 0.55 + strands.b * 0.28 + eddy.g * 0.17;
  float body = distance - (eddy.b - 0.5) * 0.037 - (fold.a - 0.5) * 0.02;
  float front = body + (strands.r - 0.5) * 0.012 + (threads.r - 0.5) * 0.0035;
  float rear = body + 0.020 + (fold.b - 0.5) * 0.048 - strands.g * 0.013;
  float loft = body - 0.035 - 0.10 * sq(eddy.a) + (strands.a - 0.5) * 0.023;
  float breaks = smoothstep(0.31, 0.76, density);
  float frontLight = exp2(-abs(front) * mix(77.0, 33.0, sq(heat)));
  float rearLight = exp2(-abs(rear) * (53.0 + 28.0 * fold.g));
  float veil = exp2(-abs(loft) * 33.0) * strands.g * strands.a;
  float atmosphere = exp2(-abs(body + 0.008) * 22.0) * (0.12 + sq(density));
  float fade = smoothstep(-0.115, -0.038, distance) * (1.0 - smoothstep(0.11, 0.19, distance));

  float smoke = atmosphere * (0.21 + heat) + veil * (0.19 + heat * 0.65);
  float fire = (frontLight * (0.13 + 1.2 * breaks) + rearLight * 0.40 * strands.g)
    * (0.05 + heat * 1.29);
  float filament = 1.0 - smoothstep(0.0007, 0.0035 + pixel, abs(front));
  float branching = 1.0 - smoothstep(0.0003, 0.0016 + pixel, abs(rear));
  float ionized = exp2(-abs(front - (strands.b - 0.5) * 0.006) * 118.0);
  float core = sq(heat) * (filament * (0.05 + 0.59 * breaks) + branching * 0.35 * sq(threads.g) +
    ionized * (0.18 + 0.38 * smoothstep(0.47, 0.82, threads.b)));

  return molten(smoke, fire, core) * fade;
}

vec3 ridgeRiver(float x, float clearance, float heat, float pixel) {
  if (clearance > 0.125) return vec3(0.0);

  float shear = 0.7 + 0.7 * exp2(-abs(clearance - 0.015) * 22.0);
  vec2 base = vec2(x * 42.0, clearance * 48.0);
  vec4 eddy = fluidNoise(
    base * vec2(0.57, 0.44) + vec2(11.0, 47.0),
    vec2(-0.38 * shear, 0.11),
    vec2(-0.24, -0.15),
    uTime
  );
  vec4 threads = fluidNoise(
    base * vec2(2.1, 4.3) + (eddy.rg - 0.5) * 2.9,
    vec2(-1.25 * shear, -0.22),
    vec2(-0.92 * shear, 0.25),
    uTime
  );
  float channel = clearance - 0.012 - sq(eddy.b) * 0.031;
  float current = channel + (threads.r - 0.5) * 0.009;
  float spray = channel - 0.041 + (threads.g - 0.5) * 0.033;
  float pools = smoothstep(0.26, 0.77, eddy.g * 0.7 + threads.b * 0.3);
  float glow = exp2(-abs(current) * mix(83.0, 45.0, pools));
  float filament = 1.0 - smoothstep(0.0007, 0.0031 + pixel, abs(current));
  float smoke = exp2(-abs(spray) * 30.0) * (0.08 + eddy.a * threads.a) * heat;
  float fire = heat * (glow * (0.22 + pools * 1.55) + exp2(-abs(spray) * 61.0) * sq(threads.g) * 0.19);
  float core = sq(heat) * (filament * pools * 0.72 + sq(glow) * 0.31) * (0.4 + threads.b);
  return molten(smoke, fire, core) * (1.0 - smoothstep(0.075, 0.125, clearance));
}

float crestGrain(float x, float seed) {
  vec2 p = vec2(x, seed);
  return (noiseField(p * vec2(54.0, 1.0)).r - 0.5) * 0.020 +
    (noiseField(p * vec2(173.0, 1.0)).g - 0.5) * 0.006 +
    (noiseField(p * vec2(566.0, 1.0)).b - 0.5) * 0.003;
}

float rockHeight(vec2 p, float pixel) {
  vec4 slab = noiseField(p * vec2(20.0, 14.0));
  vec2 fault = p + (slab.gb - 0.5) * 0.043;
  vec2 strataCell = vec2(fault.x + 0.46 * fault.y, fault.y - 0.32 * fault.x);
  float strata = abs(noiseField(strataCell * vec2(47.0, 67.0)).r - 0.5);
  vec2 chip = noiseField(fault * vec2(138.0, 169.0)).gb;
  float grit = textureLod(uNoise, fault * vec2(1.78, 2.25), max(0.0, log2(pixel * 575.0))).a;
  return 0.025 + abs(slab.r - 0.46) * 0.046 - strata * 0.013 + chip.x * 0.0045 -
    abs(chip.y - 0.5) * 0.0032 + grit * 0.0018;
}

vec3 basalt(vec2 p, float depth, float heat, float layer, float pixel) {
  float side = mix(-1.0, 1.0, smoothstep(0.42, 0.61, p.x));
  vec2 surface = vec2(p.x - side * p.y * (0.47 + layer * 0.25), p.y * 1.17 + side * p.x * 0.14 + layer * 2.33);
  float epsilon = max(0.0011, pixel);
  float height = rockHeight(surface, pixel);
  vec2 gradient = vec2(
    rockHeight(surface + vec2(epsilon, 0.0), pixel) - height,
    rockHeight(surface + vec2(0.0, epsilon), pixel) - height
  ) / epsilon;
  vec3 normal = normalize(vec3(-gradient, 1.0));
  vec3 direction = normalize(vec3(-side * 0.52, -0.82, 0.45));
  float grazing = max(dot(direction, normal), 0.0);
  float facets = mix(sq(grazing), grazing, 0.22) * (0.24 + 18.0 * height);
  float exposure = exp2(-max(depth, 0.0) * (21.0 + layer * 12.0));
  vec4 cracks = noiseField(surface * vec2(66.0, 78.0));
  float seams = smoothstep(0.29, 0.71, cracks.r) * (0.28 + 0.72 * grazing);
  float crest = exp2(-abs(depth + (cracks.b - 0.5) * 0.002) * 180.0);
  float skylight = 0.22 + 0.55 * max(normal.z, 0.0) + 0.5 * facets;
  vec3 ambient = vec3(0.024, 0.016, 0.012) * skylight * (0.48 + 0.52 * exposure);
  vec3 bounce = molten(0.62 * heat, sq(heat) * 0.50, 0.0);
  return ambient + exposure * facets * (vec3(0.075, 0.052, 0.036) + bounce) +
    crest * molten(heat * 0.72, sq(heat) * (0.04 + 0.65 * seams), 0.048 * sq(heat) * seams);
}

void main() {
  vec2 viewport = gl_FragCoord.xy / uRes;
  float aspect = uRes.x / uRes.y;
  // Cover a 16:9 frame with its right edge pinned to the panel.
  vec2 scene = vec2(
    1.0 + (viewport.x - 1.0) * min(aspect / ASPECT, 1.0),
    0.5 + (viewport.y - 0.5) * min(ASPECT / aspect, 1.0)
  );
  float pixel = 1.0 / max(uRes.y, uRes.x / ASPECT);
  float x = scene.x;
  vec2 skyline = profilesAt(x, 0.25);
  vec2 foreground = profilesAt(x, 0.75);
  float farCrest = skyline.y + crestGrain(x, 4.0) - uScroll * 0.009;
  float nearCrest = foreground.x + crestGrain(x, 11.0) - uScroll * 0.019;
  float farDepth = farCrest - scene.y;
  float nearDepth = nearCrest - scene.y;
  float edge = pixel * 1.55;
  float upperDistance = scene.y - skyline.x + uScroll * 0.029;
  float gap = -farDepth / max(skyline.x - uScroll * 0.029 - farCrest, 0.035);

  // The foreground occludes the smoke and embers. Skip those fields below the skyline.
  vec3 color = vec3(0.033, 0.030, 0.027);
  float flare = 0.82 * exp2(-sq((x - 0.628) * 24.0)) +
    0.83 * exp2(-sq((x - 0.725) * 27.0)) + 0.91 * exp2(-sq((x - 0.814) * 21.0));
  float bank = (0.27 + flare * 0.65 + smoothstep(0.87, 1.01, x) * 0.23) * smoothstep(0.45, 0.56, x);
  float leftBank = 0.63 * (1.0 - smoothstep(0.04, 0.23, x));
  float heat = (bank + leftBank) * (0.72 + 0.54 * noiseField(vec2(x * 21.0, 77.0)).g);
  if (nearDepth < edge) {
    if (farDepth < edge) {
      vec2 flow = vec2(x * ASPECT, upperDistance);
      color += plasmaSheets(flow, uTime, foreground.y, pixel) * smoothstep(0.56, 0.86, gap);
      float riverClearance = scene.y - skyline.y + uScroll * 0.009;
      color += ridgeRiver(x, riverClearance, heat, pixel) * (1.0 - smoothstep(0.18, 0.48, gap));
    }

    if (farDepth > -edge) {
      color = mix(color, basalt(scene, farDepth, heat, 0.0, pixel), smoothstep(-edge, edge, farDepth));
    }
  }

  if (nearDepth > -edge) {
    float reflectedHeat = 0.12 + bank * 0.57 * smoothstep(0.59, 0.76, x);
    color = mix(color, basalt(scene, nearDepth, reflectedHeat, 1.0, pixel), smoothstep(-edge, edge, nearDepth));
  }

  // Weakly lit airborne dust spans both the sky and the foreground.
  vec2 draft = vec2(x * 14.0 - uTime * 0.14, (scene.y - 0.58 * x) * 10.0 + 51.0);
  vec4 clouds = noiseField(draft);
  vec4 wisps = noiseField(draft * vec2(2.6, 2.8) + (clouds.rg - 0.5) * 2.7);
  float dust = smoothstep(0.13, 0.86, clouds.r * 0.55 + wisps.r * 0.45);
  float chasm = smoothstep(0.05, 0.36, gap) * (1.0 - smoothstep(0.70, 1.19, gap));
  float rockMist = exp2(-sq((farDepth - 0.067) * 9.0)) + 0.45 * exp2(-sq((nearDepth - 0.07) * 6.0));
  float haze = (0.16 + 0.68 * chasm + 0.33 * rockMist) * dust;
  color = mix(color, color * 0.87 + vec3(0.17, 0.087, 0.039), haze);
  vec3 mapped = 1.0 - exp(-max(color, 0.0));
  float grain = texelFetch(uNoise, ivec2(gl_FragCoord.xy) & ivec2(255), 0).a - 0.5;
  fragColor = vec4(mapped + grain * (0.014 + 0.016 * haze), 1.0);
}
