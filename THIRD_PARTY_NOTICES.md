# Third-Party Notices

This repository includes pure-Kuda ports and derived reference tables from the
following third-party projects and specifications.

## `std.image` — `alecharmon/smear` (MIT License)

`stdlib/image/{scale,gif,jpeg,webp}.kd` are pure-Kuda, zero-allocation ports
adapted from `https://github.com/alecharmon/smear` (`libs/{scale,gif,jpeg,webp}`).

## `std.media` — `alecharmon/smear` (MIT License)

`stdlib/media/{mp4,subs,hls,h264enc}.kd` are pure-Kuda, zero-allocation ports
adapted from `https://github.com/alecharmon/smear`:

- `libs/mp4`: ISOBMFF/MP4 box parsing, fast-start muxing, and fragmented MP4 init/segment layout
- `libs/subs`: SRT, WebVTT, and ASS/SSA subtitle parsing, formatting, and timestamp handling
- `libs/hls`: RFC 8216 HLS `.m3u8` master/media playlist parsing and writing
- `libs/h264enc`: H.264 CAVLC entropy coding, quantization, and scaling tables

## `std.audio` — `alecharmon/smear` (MIT License)

`stdlib/audio/{resample,loud,ogg}.kd` are pure-Kuda, zero-allocation ports
adapted from `https://github.com/alecharmon/smear`:

- `libs/resample`: cascaded half-band + Kaiser-sinc polyphase resampling and ITU-R BS.775 remixing
- `libs/loud`: ITU-R BS.1770-4 / EBU R128 loudness metering, K-weighting, and oversampled true-peak limiting
- `libs/opus/ogg.blood`: RFC 3533 Ogg page framing (CRC-32 `0x04c11db7`) and RFC 7845 `OpusHead`/`OpusTags` headers

(Public standards referenced by `std.audio`: ITU-R BS.1770-4, EBU R128 / Tech 3341 & 3342, ITU-R BS.775, RFC 3533, RFC 7845.)

```text
MIT License

Copyright (c) 2026 smear contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## `std.image` — RFC 6386 VP8 / WebP Notice (BSD-3-Clause)

`stdlib/image/probe.kd` and `stdlib/image/webp.kd` implement WebP container and
VP8 keyframe header probing following RFC 6386 section 9.1 (and VP8L lossless
coding per RFC 9649 section 3). RFC 6386 section 20.26 carries this notice:

```text
Copyright (c) 2010, 2011, Google Inc.  All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions
are met:

o  Redistributions of source code must retain the above copyright
   notice, this list of conditions and the following disclaimer.

o  Redistributions in binary form must reproduce the above copyright
   notice, this list of conditions and the following disclaimer in
   the documentation and/or other materials provided with the
   distribution.

o  Neither the name of Google nor the names of its contributors may
   be used to endorse or promote products derived from this software
   without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED.  IN NO EVENT SHALL THE COPYRIGHT
HOLDER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT,
INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING,
BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS
OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED
AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY
WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE
POSSIBILITY OF SUCH DAMAGE.
```
