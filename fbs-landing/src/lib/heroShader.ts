import {
  createSceneNoise,
  createSceneProfiles,
  PROFILE_TEXTURE_WIDTH,
  SCENE_TEXTURE_SIZE
} from './heroScene';
import fragmentShader from './heroScene.frag?raw';
import { clamp } from './parallax';

const VERTEX_SHADER = `#version 300 es
const vec2 TRIANGLE[3] = vec2[3](vec2(-1.0, -1.0), vec2(3.0, -1.0), vec2(-1.0, 3.0));

void main() {
  gl_Position = vec4(TRIANGLE[gl_VertexID], 0.0, 1.0);
}
`;

const MAX_PIXELS = 5_200_000;
const MAX_DPR = 3;

function compileShader(gl: WebGL2RenderingContext, type: number, source: string): WebGLShader | null {
  const shader = gl.createShader(type);
  if (!shader) return null;
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (gl.getShaderParameter(shader, gl.COMPILE_STATUS)) return shader;
  gl.deleteShader(shader);
  return null;
}

function createProgram(gl: WebGL2RenderingContext): WebGLProgram | null {
  const vertex = compileShader(gl, gl.VERTEX_SHADER, VERTEX_SHADER);
  const fragment = compileShader(gl, gl.FRAGMENT_SHADER, fragmentShader);
  const program = vertex && fragment ? gl.createProgram() : null;

  if (program && vertex && fragment) {
    gl.attachShader(program, vertex);
    gl.attachShader(program, fragment);
    gl.linkProgram(program);
    gl.detachShader(program, vertex);
    gl.detachShader(program, fragment);
  }
  gl.deleteShader(vertex);
  gl.deleteShader(fragment);
  if (program && gl.getProgramParameter(program, gl.LINK_STATUS)) return program;
  gl.deleteProgram(program);
  return null;
}

function uploadTexture(
  gl: WebGL2RenderingContext,
  slot: number,
  width: number,
  height: number,
  pixels: Uint8Array<ArrayBuffer>,
  tile: boolean
): WebGLTexture | null {
  const texture = gl.createTexture();
  if (!texture) return null;

  gl.activeTexture(gl.TEXTURE0 + slot);
  gl.bindTexture(gl.TEXTURE_2D, texture);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, width, height, 0, gl.RGBA, gl.UNSIGNED_BYTE, pixels);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, tile ? gl.REPEAT : gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, tile ? gl.REPEAT : gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, tile ? gl.LINEAR_MIPMAP_LINEAR : gl.LINEAR);
  if (tile) gl.generateMipmap(gl.TEXTURE_2D);
  return texture;
}

function createRenderer(gl: WebGL2RenderingContext) {
  const program = createProgram(gl);
  if (!program) return null;

  const noise = uploadTexture(gl, 0, SCENE_TEXTURE_SIZE, SCENE_TEXTURE_SIZE, createSceneNoise(), true);
  const profiles = uploadTexture(gl, 1, PROFILE_TEXTURE_WIDTH, 2, createSceneProfiles(), false);
  const dispose = (): void => {
    gl.deleteTexture(noise);
    gl.deleteTexture(profiles);
    gl.deleteProgram(program);
  };
  if (!noise || !profiles) {
    dispose();
    return null;
  }

  gl.useProgram(program);
  gl.uniform1i(gl.getUniformLocation(program, 'uNoise'), 0);
  gl.uniform1i(gl.getUniformLocation(program, 'uProfiles'), 1);
  const resolution = gl.getUniformLocation(program, 'uRes');
  const time = gl.getUniformLocation(program, 'uTime');
  const scroll = gl.getUniformLocation(program, 'uScroll');

  return {
    resize(width: number, height: number): void {
      gl.viewport(0, 0, width, height);
      gl.uniform2f(resolution, width, height);
    },
    render(seconds: number, progress: number): void {
      gl.uniform1f(time, seconds);
      gl.uniform1f(scroll, progress);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    },
    dispose
  };
}

function sizeCanvas(canvas: HTMLCanvasElement, renderer: NonNullable<ReturnType<typeof createRenderer>>): void {
  const { width, height } = canvas.getBoundingClientRect();
  const dpr = Math.min(window.devicePixelRatio || 1, MAX_DPR, Math.sqrt(MAX_PIXELS / Math.max(1, width * height)));
  const w = Math.max(1, Math.round(width * dpr));
  const h = Math.max(1, Math.round(height * dpr));
  if (canvas.width !== w) canvas.width = w;
  if (canvas.height !== h) canvas.height = h;
  renderer.resize(w, h);
}

export function initHeroShader(): void {
  const section = document.querySelector<HTMLElement>('.hero-section');
  const canvas = section?.querySelector<HTMLCanvasElement>('[data-hero-shader]');
  if (!section || !canvas || canvas.dataset.shaderBound === 'true') return;

  canvas.dataset.shaderBound = 'true';
  const gl = canvas.getContext('webgl2', {
    alpha: false,
    antialias: false,
    depth: false,
    stencil: false,
    powerPreference: 'high-performance'
  });
  if (!gl) return;

  const events = new AbortController();
  const { signal } = events;
  const motion = window.matchMedia('(prefers-reduced-motion: reduce)');
  let renderer = createRenderer(gl);
  let visible = false;
  let needsResize = true;
  let needsDraw = true;
  let frame = 0;
  let lastTimestamp: number | undefined;
  let elapsed = 0;

  const getProgress = (): number => {
    const { top, height } = section.getBoundingClientRect();
    return clamp(-top / Math.max(height * 0.85, 1), 0, 1);
  };
  let targetScroll = getProgress();
  let scroll = targetScroll;

  const cancelFrame = (): void => {
    window.cancelAnimationFrame(frame);
    frame = 0;
    lastTimestamp = undefined;
  };

  const tick = (timestamp: number): void => {
    frame = 0;
    if (!renderer || !visible || document.hidden) return;
    if (needsResize) {
      sizeCanvas(canvas, renderer);
      needsResize = false;
    }
    const dt = lastTimestamp === undefined ? 0 : Math.min((timestamp - lastTimestamp) / 1000, 0.05);
    lastTimestamp = timestamp;
    if (!motion.matches) {
      scroll += (targetScroll - scroll) * (1 - Math.exp(-dt * 9));
      elapsed += dt * (1 + scroll * 0.65);
    }
    renderer.render(motion.matches ? 0 : elapsed + scroll * 0.90, motion.matches ? 0 : scroll);
    needsDraw = false;
    if (!canvas.dataset.shaderReady) canvas.dataset.shaderReady = 'true';
    if (!motion.matches) schedule();
  };

  function schedule(): void {
    if (!renderer || !visible || document.hidden || (motion.matches && !needsDraw)) {
      cancelFrame();
      return;
    }
    if (!frame) frame = window.requestAnimationFrame(tick);
  }

  const onResize = (): void => {
    needsResize = true;
    needsDraw = true;
    schedule();
  };
  const resize = new ResizeObserver(onResize);
  resize.observe(canvas);
  const intersection = new IntersectionObserver(([entry]) => {
    visible = entry?.isIntersecting ?? false;
    if (visible) targetScroll = getProgress();
    schedule();
  });
  intersection.observe(section);

  motion.addEventListener('change', () => {
    needsDraw = true;
    lastTimestamp = undefined;
    schedule();
  }, { signal });
  document.addEventListener('visibilitychange', schedule, { signal });
  window.addEventListener('scroll', () => {
    if (visible && !motion.matches) targetScroll = getProgress();
  }, { passive: true, signal });
  window.addEventListener('resize', onResize, { passive: true, signal });

  canvas.addEventListener('webglcontextlost', (event) => {
    event.preventDefault();
    cancelFrame();
    renderer = null;
    delete canvas.dataset.shaderReady;
  }, { signal });
  canvas.addEventListener('webglcontextrestored', () => {
    renderer = createRenderer(gl);
    onResize();
  }, { signal });
  document.addEventListener('astro:after-swap', () => {
    if (canvas.isConnected) return;
    cancelFrame();
    intersection.disconnect();
    resize.disconnect();
    events.abort();
    renderer?.dispose();
  }, { signal });
}
