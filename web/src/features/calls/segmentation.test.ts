import { describe, expect, it } from 'vitest';
import { isSoftwareRenderer, segmentSize } from './segmentation';

describe('isSoftwareRenderer', () => {
  it('knows the software renderers', () => {
    for (const name of [
      'ANGLE (Google, Vulkan 1.3.0 (SwiftShader Device (Subzero) (0x0000C0DE)), SwiftShader driver)',
      'Google SwiftShader',
      'llvmpipe (LLVM 15.0.7, 256 bits)',
      'Mesa softpipe',
      'ANGLE (Microsoft, Microsoft Basic Render Driver Direct3D11 vs_5_0 ps_5_0, D3D11)',
    ]) {
      expect(isSoftwareRenderer(name), name).toBe(true);
    }
  });

  it('leaves graphics cards to the graphics card', () => {
    for (const name of [
      'ANGLE (Intel, Mesa Intel(R) UHD Graphics 620 (KBL GT2), OpenGL 4.6)',
      'ANGLE (NVIDIA, NVIDIA GeForce RTX 3060 Direct3D11 vs_5_0 ps_5_0, D3D11)',
      'Apple M1',
      'ANGLE (AMD, AMD Radeon Graphics (radeonsi, renoir, LLVM 15.0.7, DRM 3.49), OpenGL 4.6)',
      'WebKit WebGL',
    ]) {
      expect(isSoftwareRenderer(name), name).toBe(false);
    }
  });
});

describe('segmentSize', () => {
  it('brings a camera down to 320 on its longest side, keeping its shape', () => {
    expect(segmentSize(1280, 720)).toEqual({ width: 320, height: 180 });
    expect(segmentSize(640, 480)).toEqual({ width: 320, height: 240 });
    expect(segmentSize(720, 1280)).toEqual({ width: 180, height: 320 });
  });

  it('leaves a picture that is small already as it is', () => {
    expect(segmentSize(320, 180)).toBeNull();
    expect(segmentSize(160, 120)).toBeNull();
    expect(segmentSize(0, 0)).toBeNull();
  });
});
