package gfx3d

// Init deterministically initializes all 64 PBR materials, 16,384 spatial scene
// instances, and 256 x 64 = 16,384 skeletal character joints identically to C23 & wasm32.
func (a *SceneArena) Init(seed uint32) {
	rng := seed
	if rng == 0 {
		rng = DefaultSeed
	}
	for m := 0; m < NumMaterials; m++ {
		rf := rngF32(&rng)
		mf := rngF32(&rng)
		of := rngF32(&rng)
		a.MatRoughness[m] = 0.08 + 0.88*rf
		if (m & 3) == 0 {
			a.MatMetalness[m] = 0.7 + 0.3*mf
		} else {
			a.MatMetalness[m] = 0.05 * mf
		}
		if m >= 52 {
			a.MatOpacity[m] = 0.35 + 0.55*of
		} else {
			a.MatOpacity[m] = 1.0
		}
	}
	for i := 0; i < NumInstances; i++ {
		gx := uint32(i) & 31
		gy := (uint32(i) >> 5) & 15
		gz := (uint32(i) >> 9) & 31
		jx := rngF32(&rng) - 0.5
		jy := rngF32(&rng) - 0.5
		jz := rngF32(&rng) - 0.5
		a.InstBaseX[i] = (float32(gx)-15.5)*6.0 + jx*3.5
		a.InstBaseY[i] = (float32(gy)-7.5)*4.0 + jy*2.5
		a.InstBaseZ[i] = (float32(gz)-15.5)*6.0 + jz*3.5
		hx := 0.45 + rngF32(&rng)*1.35
		hy := 0.45 + rngF32(&rng)*1.65
		hz := 0.45 + rngF32(&rng)*1.35
		a.InstHalfX[i], a.InstHalfY[i], a.InstHalfZ[i] = hx, hy, hz
		a.InstInvHX[i], a.InstInvHY[i], a.InstInvHZ[i] = 1.0/hx, 1.0/hy, 1.0/hz
		a.InstPhase[i] = rngF32(&rng)
		mat := rngNext(&rng) & 63
		pipe := (mat >> 3) & 7
		var pass uint8
		if mat >= 58 {
			pass = 2
		} else if mat >= 52 {
			pass = 1
		}
		a.InstMaterial[i] = uint8(mat)
		a.InstPipeline[i] = uint8(pipe)
		a.InstPass[i] = pass
		a.InstMesh[i] = uint16(rngNext(&rng) & 255)
	}
	for k := 0; k < 8; k++ {
		a.BVHNodes[k] = 0
	}
	a.BoneParent[0] = -1
	for b := 1; b <= 5; b++ {
		a.BoneParent[b] = int32(b - 1)
	}
	a.BoneParent[6], a.BoneParent[7], a.BoneParent[8] = 5, 6, 7
	a.BoneParent[9], a.BoneParent[10], a.BoneParent[11] = 7, 7, 7
	a.BoneParent[12], a.BoneParent[13], a.BoneParent[14], a.BoneParent[15] = 5, 12, 13, 14
	for f := 0; f < 5; f++ {
		base := 16 + f*3
		a.BoneParent[base] = 15
		a.BoneParent[base+1] = int32(base)
		a.BoneParent[base+2] = int32(base + 1)
	}
	a.BoneParent[31], a.BoneParent[32], a.BoneParent[33] = 13, 14, 4
	a.BoneParent[34], a.BoneParent[35], a.BoneParent[36], a.BoneParent[37] = 5, 34, 35, 36
	for f := 0; f < 5; f++ {
		base := 38 + f*3
		a.BoneParent[base] = 37
		a.BoneParent[base+1] = int32(base)
		a.BoneParent[base+2] = int32(base + 1)
	}
	a.BoneParent[53], a.BoneParent[54], a.BoneParent[55] = 35, 36, 33
	a.BoneParent[56], a.BoneParent[57], a.BoneParent[58], a.BoneParent[59] = 0, 56, 57, 58
	a.BoneParent[60], a.BoneParent[61], a.BoneParent[62], a.BoneParent[63] = 0, 60, 61, 62

	var restWX, restWY, restWZ [BonesPerRig]float32
	for r := 0; r < NumRigs; r++ {
		ro := r * 16
		for k := 0; k < 16; k++ {
			a.RigRoots[ro+k] = 0
		}
		a.RigRoots[ro+0], a.RigRoots[ro+5], a.RigRoots[ro+10], a.RigRoots[ro+15] = 1, 1, 1, 1
		a.RigRoots[ro+12] = (float32(r&15) - 7.5) * 4.0
		a.RigRoots[ro+14] = (float32(r>>4) - 7.5) * 4.0
		for b := 0; b < BonesPerRig; b++ {
			j := r*BonesPerRig + b
			lx := (rngF32(&rng) - 0.5) * 0.30
			ly := 0.12 + rngF32(&rng)*0.22
			lz := (rngF32(&rng) - 0.5) * 0.20
			a.JointRestTX[j], a.JointRestTY[j], a.JointRestTZ[j] = lx, ly, lz
			a.JointFreq[j] = 0.8 + rngF32(&rng)*2.4
			a.JointPhase[j] = rngF32(&rng) * 6.28318531
			p := a.BoneParent[b]
			if p < 0 {
				restWX[b], restWY[b], restWZ[b] = a.RigRoots[ro+12]+lx, a.RigRoots[ro+13]+ly, a.RigRoots[ro+14]+lz
			} else {
				restWX[b], restWY[b], restWZ[b] = restWX[p]+lx, restWY[p]+ly, restWZ[p]+lz
			}
			io := j * 16
			for k := 0; k < 16; k++ {
				a.InvBindMats[io+k] = 0
			}
			a.InvBindMats[io+0], a.InvBindMats[io+5], a.InvBindMats[io+10], a.InvBindMats[io+15] = 1, 1, 1, 1
			a.InvBindMats[io+12], a.InvBindMats[io+13], a.InvBindMats[io+14] = -restWX[b], -restWY[b], -restWZ[b]
		}
	}
}

func buildCameraVPAndPlanes(frameIdx uint32, planes, absPlanes *[24]float32, viewRow2 *[4]float32) {
	t := float32(frameIdx) * 0.016666668
	angle := t*0.35 + 0.40
	ex := float32(84.0) * gosxCosf(angle)
	ey := float32(26.0) + float32(10.0)*gosxSinf(t*0.50)
	ez := float32(84.0) * gosxSinf(angle)

	fx, fy, fz := -ex, -ey, -ez
	flen := 1.0 / gosxSqrtf(fx*fx+fy*fy+fz*fz)
	fx, fy, fz = fx*flen, fy*flen, fz*flen
	sx, sy, sz := -fz, float32(0.0), fx
	slen := 1.0 / gosxSqrtf(sx*sx+sz*sz)
	sx, sz = sx*slen, sz*slen
	ux, uy, uz := sy*fz-sz*fy, sz*fx-sx*fz, sx*fy-sy*fx

	var view, proj, vp [16]float32
	view[0], view[4], view[8], view[12] = sx, sy, sz, -(sx*ex + sy*ey + sz*ez)
	view[1], view[5], view[9], view[13] = ux, uy, uz, -(ux*ex + uy*ey + uz*ez)
	view[2], view[6], view[10], view[14] = -fx, -fy, -fz, (fx*ex + fy*ey + fz*ez)
	view[15] = 1.0
	viewRow2[0], viewRow2[1], viewRow2[2], viewRow2[3] = view[2], view[6], view[10], view[14]

	const (
		focal  float32 = 1.7320508
		aspect float32 = 1.7777778
		nearZ  float32 = 1.0
		farZ   float32 = 320.0
	)
	proj[0], proj[5] = focal/aspect, focal
	proj[10], proj[11], proj[14] = farZ/(nearZ-farZ), -1.0, (nearZ*farZ)/(nearZ-farZ)
	mat4MulSlice(vp[:], proj[:], view[:])

	r0 := [4]float32{vp[0], vp[4], vp[8], vp[12]}
	r1 := [4]float32{vp[1], vp[5], vp[9], vp[13]}
	r2 := [4]float32{vp[2], vp[6], vp[10], vp[14]}
	r3 := [4]float32{vp[3], vp[7], vp[11], vp[15]}
	raw := [6][4]float32{
		{r3[0] + r0[0], r3[1] + r0[1], r3[2] + r0[2], r3[3] + r0[3]},
		{r3[0] - r0[0], r3[1] - r0[1], r3[2] - r0[2], r3[3] - r0[3]},
		{r3[0] + r1[0], r3[1] + r1[1], r3[2] + r1[2], r3[3] + r1[3]},
		{r3[0] - r1[0], r3[1] - r1[1], r3[2] - r1[2], r3[3] - r1[3]},
		r2,
		{r3[0] - r2[0], r3[1] - r2[1], r3[2] - r2[2], r3[3] - r2[3]},
	}
	for p := 0; p < 6; p++ {
		nx, ny, nz, nw := raw[p][0], raw[p][1], raw[p][2], raw[p][3]
		invL := 1.0 / gosxSqrtf(nx*nx+ny*ny+nz*nz)
		px, py, pz, pw := nx*invL, ny*invL, nz*invL, nw*invL
		planes[p*4+0], planes[p*4+1], planes[p*4+2], planes[p*4+3] = px, py, pz, pw
		absPlanes[p*4+0], absPlanes[p*4+1], absPlanes[p*4+2], absPlanes[p*4+3] = gosxAbsf(px), gosxAbsf(py), gosxAbsf(pz), 0
	}
}

func (a *SceneArena) updateLeavesSoA(s1, c1, s2, c2 float32) {
	leafBase := NumInstances * 8
	for i := 0; i < NumInstances; i++ {
		ph := a.InstPhase[i]
		oma := 1.0 - ph
		osc1 := s1*ph + c1*oma
		osc2 := s2*oma - c2*ph
		cx := a.InstBaseX[i] + osc1*2.25
		cy := a.InstBaseY[i] + osc2*1.50
		cz := a.InstBaseZ[i] + (osc1-osc2)*1.75
		ex, ey, ez := a.InstHalfX[i], a.InstHalfY[i], a.InstHalfZ[i]
		a.CurCX[i], a.CurCY[i], a.CurCZ[i], a.CurOsc[i] = cx, cy, cz, osc1
		loX, loY, loZ := cx-ex, cy-ey, cz-ez
		hiX, hiY, hiZ := cx+ex, cy+ey, cz+ez
		a.LeafMinX[i], a.LeafMinY[i], a.LeafMinZ[i] = loX, loY, loZ
		a.LeafMaxX[i], a.LeafMaxY[i], a.LeafMaxZ[i] = hiX, hiY, hiZ
		no := leafBase + i*8
		a.BVHNodes[no+0], a.BVHNodes[no+1], a.BVHNodes[no+2], a.BVHNodes[no+3] = loX, loY, loZ, float32(i)
		a.BVHNodes[no+4], a.BVHNodes[no+5], a.BVHNodes[no+6], a.BVHNodes[no+7] = hiX, hiY, hiZ, 1.0
	}
}

func (a *SceneArena) compactVisibleBitset() uint32 {
	a.Stats.WorldMin = Vec4f{a.BVHNodes[8], a.BVHNodes[9], a.BVHNodes[10], 0}
	a.Stats.WorldMax = Vec4f{a.BVHNodes[12], a.BVHNodes[13], a.BVHNodes[14], 0}
	var visCount uint32
	for w := 0; w < VisWords; w++ {
		base := w * 32
		var mask uint32
		for b := 0; b < 32; b++ {
			idx := base + b
			if a.FrustumMinD[idx] >= 0.0 {
				mask |= 1 << uint(b)
				a.VisibleIDs[visCount] = uint32(idx)
				visCount++
			}
		}
		a.VisBits[w] = mask
	}
	a.Stats.VisibleCount = visCount
	return visCount
}

func (a *SceneArena) composeLocalTRS(sAnim, cAnim float32) {
	for j := 0; j < NumJoints; j++ {
		ph, fr := a.JointPhase[j], a.JointFreq[j]
		wa := sAnim*(0.28*fr) + cAnim*(0.06*ph-0.18)
		wb := cAnim*(0.22*fr) - sAnim*(0.05*ph-0.15)
		wc := (wa - wb) * 0.50
		qx, qy, qz, qw := wa*0.35, wb*0.40, wc*0.30, float32(1.0)
		invLen := 1.0 / gosxSqrtf(((qx*qx+qy*qy)+qz*qz)+qw*qw)
		qx, qy, qz, qw = qx*invLen, qy*invLen, qz*invLen, qw*invLen
		sx, sy, sz := 1.0+wa*0.05, 1.0+wb*0.05, 1.0-wc*0.05
		x2, y2, z2 := qx+qx, qy+qy, qz+qz
		xx, xy, xz := qx*x2, qx*y2, qx*z2
		yy, yz, zz := qy*y2, qy*z2, qz*z2
		wx, wy, wz := qw*x2, qw*y2, qw*z2
		lo := j * 16
		a.LocalMats[lo+0], a.LocalMats[lo+1], a.LocalMats[lo+2], a.LocalMats[lo+3] = (1.0-(yy+zz))*sx, (xy+wz)*sx, (xz-wy)*sx, 0
		a.LocalMats[lo+4], a.LocalMats[lo+5], a.LocalMats[lo+6], a.LocalMats[lo+7] = (xy-wz)*sy, (1.0-(xx+zz))*sy, (yz+wx)*sy, 0
		a.LocalMats[lo+8], a.LocalMats[lo+9], a.LocalMats[lo+10], a.LocalMats[lo+11] = (xz+wy)*sz, (yz-wx)*sz, (1.0-(xx+yy))*sz, 0
		a.LocalMats[lo+12], a.LocalMats[lo+13], a.LocalMats[lo+14], a.LocalMats[lo+15] = a.JointRestTX[j]+wa*0.015, a.JointRestTY[j]+wb*0.010, a.JointRestTZ[j]+wc*0.015, 1.0
	}
}

// Kernel1BVHCullPureGo runs Kernel 1 in zero-alloc pure Go (used under -race / non-amd64 / parity tests).
func (a *SceneArena) Kernel1BVHCullPureGo(frameIdx uint32) uint32 {
	t := float32(frameIdx) * 0.016666668
	var planes, absPlanes [24]float32
	var viewRow2 [4]float32
	buildCameraVPAndPlanes(frameIdx, &planes, &absPlanes, &viewRow2)
	a.updateLeavesSoA(gosxSinf(t*1.70), gosxCosf(t*1.70), gosxSinf(t*2.30), gosxCosf(t*2.30))

	for n := NumInstances - 1; n >= 1; n-- {
		lo, ro, dst := (2*n)*8, (2*n+1)*8, n*8
		for k := 0; k < 4; k++ {
			if a.BVHNodes[lo+k] < a.BVHNodes[ro+k] {
				a.BVHNodes[dst+k] = a.BVHNodes[lo+k]
			} else {
				a.BVHNodes[dst+k] = a.BVHNodes[ro+k]
			}
			if a.BVHNodes[lo+4+k] > a.BVHNodes[ro+4+k] {
				a.BVHNodes[dst+4+k] = a.BVHNodes[lo+4+k]
			} else {
				a.BVHNodes[dst+4+k] = a.BVHNodes[ro+4+k]
			}
		}
	}
	r2x, r2y, r2z, r2w := viewRow2[0], viewRow2[1], viewRow2[2], viewRow2[3]
	for i := 0; i < NumInstances; i++ {
		cx, cy, cz := a.CurCX[i], a.CurCY[i], a.CurCZ[i]
		ex, ey, ez := a.InstHalfX[i], a.InstHalfY[i], a.InstHalfZ[i]
		minD := float32(1e30)
		for p := 0; p < 6; p++ {
			po := p * 4
			dc := ((planes[po+0]*cx + planes[po+1]*cy) + planes[po+2]*cz) + planes[po+3]
			de := (absPlanes[po+0]*ex + absPlanes[po+1]*ey) + absPlanes[po+2]*ez
			d := dc + de
			if d < minD {
				minD = d
			}
		}
		a.FrustumMinD[i] = minD
		a.InstDepth[i] = -(((r2x*cx + r2y*cy) + r2z*cz) + r2w)
	}
	return a.compactVisibleBitset()
}

// Kernel2SkeletalSkinPureGo runs Kernel 2 in zero-alloc pure Go.
func (a *SceneArena) Kernel2SkeletalSkinPureGo(frameIdx uint32) {
	t := float32(frameIdx) * 0.016666668
	a.composeLocalTRS(gosxSinf(t*2.10), gosxCosf(t*2.10))
	for r := 0; r < NumRigs; r++ {
		baseJ, ro := r*BonesPerRig, r*16
		mat4MulSlice(a.WorldScratch[0:16], a.RigRoots[ro:ro+16], a.LocalMats[baseJ*16:baseJ*16+16])
		mat4MulSlice(a.SkinMats[baseJ*16:baseJ*16+16], a.WorldScratch[0:16], a.InvBindMats[baseJ*16:baseJ*16+16])
		for b := 1; b < BonesPerRig; b++ {
			p, j := int(a.BoneParent[b]), baseJ+b
			mat4MulSlice(a.WorldScratch[b*16:b*16+16], a.WorldScratch[p*16:p*16+16], a.LocalMats[j*16:j*16+16])
			mat4MulSlice(a.SkinMats[j*16:j*16+16], a.WorldScratch[b*16:b*16+16], a.InvBindMats[j*16:j*16+16])
		}
	}
	for j := 0; j < NumJoints; j++ {
		so := j * 16
		m00, m10, m20 := a.SkinMats[so+0], a.SkinMats[so+1], a.SkinMats[so+2]
		m01, m11, m21 := a.SkinMats[so+4], a.SkinMats[so+5], a.SkinMats[so+6]
		m02, m12, m22 := a.SkinMats[so+8], a.SkinMats[so+9], a.SkinMats[so+10]
		c00, c10, c20 := m11*m22-m21*m12, m21*m02-m01*m22, m01*m12-m11*m02
		c01, c11, c21 := m12*m20-m22*m10, m22*m00-m02*m20, m02*m10-m12*m00
		c02, c12, c22 := m10*m21-m20*m11, m20*m01-m00*m21, m00*m11-m10*m01
		det := (m00*c00 + m10*c10) + m20*c20
		inv := 1.0 / det
		no := j * 12
		a.NormalMats[no+0], a.NormalMats[no+1], a.NormalMats[no+2], a.NormalMats[no+3] = c00*inv, c10*inv, c20*inv, det
		a.NormalMats[no+4], a.NormalMats[no+5], a.NormalMats[no+6], a.NormalMats[no+7] = c01*inv, c11*inv, c21*inv, 0
		a.NormalMats[no+8], a.NormalMats[no+9], a.NormalMats[no+10], a.NormalMats[no+11] = c02*inv, c12*inv, c22*inv, 0
	}
}

// Kernel3DrawSortPackPureGo runs Kernel 3 (64-bit LSD radix sort + 128B uniform arena pack) in zero-alloc Go.
func (a *SceneArena) Kernel3DrawSortPackPureGo(_ uint32) uint32 {
	n := int(a.Stats.VisibleCount)
	for p := 0; p < 8; p++ {
		for b := 0; b < 256; b++ {
			a.RadixHist[p][b] = 0
		}
	}
	for k := 0; k < n; k++ {
		id := a.VisibleIDs[k]
		d := a.InstDepth[id]
		if d < 0 {
			d = 0
		} else if d > 511 {
			d = 511
		}
		qdepth := uint32(d * 64.0)
		pass := uint32(a.InstPass[id])
		depthKey := qdepth
		if pass != 0 {
			depthKey = 0xFFFFFF - qdepth
		}
		key := (uint64(pass) << 62) |
			(uint64(a.InstPipeline[id]) << 58) |
			(uint64(a.InstMaterial[id]) << 50) |
			(uint64(depthKey) << 26) |
			(uint64(a.InstMesh[id]) << 14) |
			uint64(id)
		a.SortKeysA[k] = key
		for p := uint(0); p < 8; p++ {
			a.RadixHist[p][(key>>(p*8))&0xFF]++
		}
	}
	src, dst := a.SortKeysA[:n], a.SortKeysB[:n]
	if n > 1 {
		for pass := 0; pass < 8; pass++ {
			h := &a.RadixHist[pass]
			trivial := false
			for b := 0; b < 256; b++ {
				if h[b] == uint32(n) {
					trivial = true
					break
				}
			}
			if trivial {
				continue
			}
			var sum uint32
			for b := 0; b < 256; b++ {
				c := h[b]
				h[b] = sum
				sum += c
			}
			shift := uint(pass * 8)
			for i := 0; i < n; i++ {
				k := src[i]
				pos := h[(k>>shift)&0xFF]
				h[(k>>shift)&0xFF] = pos + 1
				dst[pos] = k
			}
			src, dst = dst, src
		}
	}
	var pipeSwitches, matSwitches uint32
	prevPipe, prevMat := uint32(0xFFFFFFFF), uint32(0xFFFFFFFF)
	for k := 0; k < n; k++ {
		key := src[k]
		id, pass := uint32(key&0x3FFF), uint32((key>>62)&0x3)
		pipe, mat := uint32(a.InstPipeline[id]), uint32(a.InstMaterial[id])
		if pipe != prevPipe {
			pipeSwitches++
			prevPipe, prevMat = pipe, 0xFFFFFFFF
		}
		if mat != prevMat {
			matSwitches++
			prevMat = mat
		}
		u := a.CurOsc[id] * 0.5
		u2 := u * u
		invD := 1.0 / (1.0 + u2)
		cY, sY := (1.0-u2)*invD, (2.0*u)*invD
		hx, hy, hz := a.InstHalfX[id], a.InstHalfY[id], a.InstHalfZ[id]
		ihx, ihy, ihz := a.InstInvHX[id], a.InstInvHY[id], a.InstInvHZ[id]
		so := k * UniformFloats
		a.UniformArena[so+0], a.UniformArena[so+1], a.UniformArena[so+2], a.UniformArena[so+3] = cY*hx, 0, (-sY)*hx, 0
		a.UniformArena[so+4], a.UniformArena[so+5], a.UniformArena[so+6], a.UniformArena[so+7] = 0, hy, 0, 0
		a.UniformArena[so+8], a.UniformArena[so+9], a.UniformArena[so+10], a.UniformArena[so+11] = sY*hz, 0, cY*hz, 0
		a.UniformArena[so+12], a.UniformArena[so+13], a.UniformArena[so+14], a.UniformArena[so+15] = a.CurCX[id], a.CurCY[id], a.CurCZ[id], 1.0
		a.UniformArena[so+16], a.UniformArena[so+17], a.UniformArena[so+18], a.UniformArena[so+19] = cY*ihx, 0, (-sY)*ihx, (hx*hy)*hz
		a.UniformArena[so+20], a.UniformArena[so+21], a.UniformArena[so+22], a.UniformArena[so+23] = 0, ihy, 0, 0
		a.UniformArena[so+24], a.UniformArena[so+25], a.UniformArena[so+26], a.UniformArena[so+27] = sY*ihz, 0, cY*ihz, 0
		a.UniformArena[so+28], a.UniformArena[so+29], a.UniformArena[so+30], a.UniformArena[so+31] = a.MatRoughness[mat], a.MatMetalness[mat], a.MatOpacity[mat], a.InstDepth[id]
		co := k * 4
		a.DrawCmds[co+0], a.DrawCmds[co+1], a.DrawCmds[co+2], a.DrawCmds[co+3] = id, uint32(k*128), (pipe<<16)|mat, pass
	}
	a.Stats.PipelineSwitches, a.Stats.MaterialSwitches = pipeSwitches, matSwitches
	return uint32(n)
}

// StepFramePureGo runs all 3 frame kernels in zero-alloc pure Go.
func (a *SceneArena) StepFramePureGo(frameIdx uint32) uint32 {
	a.Kernel1BVHCullPureGo(frameIdx)
	a.Kernel2SkeletalSkinPureGo(frameIdx)
	return a.Kernel3DrawSortPackPureGo(frameIdx)
}
