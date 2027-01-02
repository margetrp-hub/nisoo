#!/usr/bin/env python3
"""
Nisoo Offline 2.5D Character Foundry Pipeline (`scripts/forge-25d-character.py`)

Turns pixel-locked Nano Banana / Gemini chroma-key (#00FF00) master + structural layers
+ expression variants + 4x3 Q-version sticker sheet into a pre-tuned, consumer-ready
Nisoo character bundle (`go/webui/public/puppets/<id>/` & `go/webui/public/stickers/<id>/`)
with built-in 2x zoomed eye-symmetry L1 quality verification.

Usage:
  python scripts/forge-25d-character.py --spec path/to/character-spec.json
"""

import argparse
import json
import math
import os
import sys
from collections import deque
from PIL import Image, ImageDraw

TARGET_W, TARGET_H = 768, 1024

DEFAULT_STICKER_META = [
    ("got_it", "收到啦", "日常", ["ack", "ok", "greeting"], "idle"),
    ("coding", "处理中", "进展", ["coding", "work", "engineering"], "working"),
    ("inspect_logs", "梳理查核", "思考", ["thinking", "debug", "search"], "thinking"),
    ("tests_passed", "验收通过", "进展", ["verified", "pass", "success"], "celebrating"),
    ("delivered", "已交付", "进展", ["deliver", "done", "ship"], "celebrating"),
    ("celebrate", "庆祝", "进展", ["celebrate", "happy", "party"], "celebrating"),
    ("bug_hunt", "精细核查", "思考", ["bug", "fix", "work"], "working"),
    ("oom_panic", "等你确认", "提醒", ["approval", "alert", "wait"], "error"),
    ("coffee_break", "小憩片刻", "日常", ["rest", "coffee", "chill"], "resting"),
    ("goodnight", "晚安", "日常", ["sleep", "goodnight", "night"], "sleeping"),
    ("heart", "暖心陪伴", "互动", ["love", "heart", "thanks"], "speaking"),
    ("peek", "探头", "互动", ["peek", "shy", "idle"], "idle"),
]


def chroma_key_green(im: Image.Image, interior_holes: bool = True) -> Image.Image:
    """Broadcast-grade chroma-key #00FF00 extraction with smooth alpha ramp and edge color decontamination."""
    rgba = im.convert("RGBA")
    w, h = rgba.size
    px = rgba.load()

    is_bg = bytearray(w * h)
    q = deque()

    def try_enq(x, y):
        idx = y * w + x
        if is_bg[idx]:
            return
        r, g, b, _ = px[x, y]
        mx = r if r > b else b
        spill = g - mx
        if g >= 105 and spill >= 26:
            is_bg[idx] = 1
            q.append((x, y))

    for x in range(w):
        try_enq(x, 0)
        try_enq(x, h - 1)
    for y in range(h):
        try_enq(0, y)
        try_enq(w - 1, y)

    while q:
        x, y = q.popleft()
        if x > 0:
            try_enq(x - 1, y)
        if x + 1 < w:
            try_enq(x + 1, y)
        if y > 0:
            try_enq(x, y - 1)
        if y + 1 < h:
            try_enq(x, y + 1)

    if interior_holes:
        for y in range(h):
            ro = y * w
            for x in range(w):
                if not is_bg[ro + x]:
                    r, g, b, _ = px[x, y]
                    mx = r if r > b else b
                    if g >= 130 and (g - mx) >= 42:
                        is_bg[ro + x] = 1

    near_bg = bytearray(w * h)
    for y in range(h):
        y0 = max(0, y - 2)
        y1 = min(h - 1, y + 2)
        for x in range(w):
            if is_bg[y * w + x]:
                continue
            x0 = max(0, x - 2)
            x1 = min(w - 1, x + 2)
            found = False
            for ny in range(y0, y1 + 1):
                ro = ny * w
                for nx in range(x0, x1 + 1):
                    if is_bg[ro + nx]:
                        found = True
                        break
                if found:
                    break
            if found:
                near_bg[y * w + x] = 1

    out = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    opx = out.load()
    for y in range(h):
        ro = y * w
        for x in range(w):
            r, g, b, a = px[x, y]
            if is_bg[ro + x]:
                opx[x, y] = (0, 0, 0, 0)
                continue
            mx = r if r > b else b
            spill = g - mx
            if near_bg[ro + x]:
                ng = min(g, mx + 2)
                if spill >= 18:
                    frac = max(0.0, min(1.0, (44.0 - spill) / 26.0))
                    na = int(round(a * frac))
                else:
                    na = a
                if spill >= 10:
                    ng = min(ng, (r + b) // 2 + 4)
                if 0 < na < 220:
                    sr, sg, sb, scnt = 0, 0, 0, 0
                    for dy_c in (-1, 0, 1):
                        ny_c = y + dy_c
                        if 0 <= ny_c < h:
                            for dx_c in (-1, 0, 1):
                                nx_c = x + dx_c
                                if 0 <= nx_c < w and not is_bg[ny_c * w + nx_c] and not near_bg[ny_c * w + nx_c]:
                                    cr, cg, cb, _ = px[nx_c, ny_c]
                                    sr += cr
                                    sg += cg
                                    sb += cb
                                    scnt += 1
                    if scnt > 0:
                        r, ng, b = sr // scnt, sg // scnt, sb // scnt
                opx[x, y] = (r, ng, b, na)
            else:
                if spill > 22 and g > 110:
                    ng = min(g, mx + 12)
                    opx[x, y] = (r, ng, b, a)
                else:
                    opx[x, y] = (r, g, b, a)
    return out


def alpha_bbox(im: Image.Image, min_a: int = 24):
    w, h = im.size
    px = im.load()
    x0, y0, x1, y1 = w, h, 0, 0
    found = False
    for y in range(h):
        for x in range(w):
            if px[x, y][3] >= min_a:
                if x < x0:
                    x0 = x
                if y < y0:
                    y0 = y
                if x + 1 > x1:
                    x1 = x + 1
                if y + 1 > y1:
                    y1 = y + 1
                found = True
    return (x0, y0, x1, y1) if found else None


def find_best_shift(ref_im: Image.Image, mov_im: Image.Image, roi, max_shift: int = 10):
    ref_px = ref_im.load()
    mov_px = mov_im.load()
    x0, y0, x1, y1 = roi
    w, h = ref_im.size
    pts = []
    for y in range(y0, y1, 3):
        for x in range(x0, x1, 3):
            r, g, b, a = ref_px[x, y]
            if a > 200:
                pts.append((x, y, r, g, b))
    if not pts:
        return 0, 0
    best_dx, best_dy, best_err = 0, 0, float("inf")
    for dy in range(-max_shift, max_shift + 1, 2):
        for dx in range(-max_shift, max_shift + 1, 2):
            err = 0
            for x, y, rr, rg, rb in pts:
                nx, ny = x + dx, y + dy
                if 0 <= nx < w and 0 <= ny < h:
                    mr, mg, mb, ma = mov_px[nx, ny]
                    err += (abs(rr - mr) + abs(rg - mg) + abs(rb - mb)) if ma > 128 else 260
                else:
                    err += 260
            if err < best_err:
                best_err, best_dx, best_dy = err, dx, dy
    cx, cy = best_dx, best_dy
    for dy in range(cy - 2, cy + 3):
        for dx in range(cx - 2, cx + 3):
            err = 0
            for x, y, rr, rg, rb in pts:
                nx, ny = x + dx, y + dy
                if 0 <= nx < w and 0 <= ny < h:
                    mr, mg, mb, ma = mov_px[nx, ny]
                    err += (abs(rr - mr) + abs(rg - mg) + abs(rb - mb)) if ma > 128 else 260
                else:
                    err += 260
            if err < best_err:
                best_err, best_dx, best_dy = err, dx, dy
    return best_dx, best_dy


def shift_image(im: Image.Image, dx: int, dy: int) -> Image.Image:
    if dx == 0 and dy == 0:
        return im
    out = Image.new("RGBA", im.size, (0, 0, 0, 0))
    out.paste(im, (-dx, -dy))
    return out


def rgb_dist(c1, c2):
    return math.sqrt((c1[0] - c2[0]) ** 2 + (c1[1] - c2[1]) ** 2 + (c1[2] - c2[2]) ** 2)


def remove_tiny_specks(im: Image.Image, min_pixels: int = 16):
    w, h = im.size
    px = im.load()
    seen = bytearray(w * h)
    for y in range(h):
        for x in range(w):
            idx = y * w + x
            if seen[idx] or px[x, y][3] < 24:
                continue
            comp = []
            q = deque([(x, y)])
            seen[idx] = 1
            while q:
                cx, cy = q.popleft()
                comp.append((cx, cy))
                for nx, ny in ((cx - 1, cy), (cx + 1, cy), (cx, cy - 1), (cx, cy + 1)):
                    if 0 <= nx < w and 0 <= ny < h:
                        nidx = ny * w + nx
                        if not seen[nidx] and px[nx, ny][3] >= 24:
                            seen[nidx] = 1
                            q.append((nx, ny))
            if len(comp) < min_pixels:
                for cx, cy in comp:
                    px[cx, cy] = (0, 0, 0, 0)


def load_norm(path: str) -> Image.Image:
    im = Image.open(path).convert("RGB")
    if im.size != (TARGET_W, TARGET_H):
        im = im.resize((TARGET_W, TARGET_H), Image.Resampling.LANCZOS)
    return im


def forge_character(spec: dict):
    persona_id = spec["personaId"].strip()
    display_name = spec.get("displayName") or persona_id
    repo_root = os.path.abspath(spec.get("repoRoot") or os.path.join(os.path.dirname(__file__), ".."))
    puppet_out = os.path.join(repo_root, "go", "webui", "public", "puppets", persona_id)
    rig_out = os.path.join(puppet_out, "rig")
    sticker_out = os.path.join(repo_root, "go", "webui", "public", "stickers", persona_id)
    qa_out = spec.get("qaOutDir") or os.path.join(repo_root, "dist", "qa", persona_id)
    os.makedirs(rig_out, exist_ok=True)
    os.makedirs(qa_out, exist_ok=True)

    sources = spec["sources"]
    master_rgba = chroma_key_green(load_norm(sources["master"]))
    back_hair_rgba = chroma_key_green(load_norm(sources["back_hair"]))
    body_rgba = chroma_key_green(load_norm(sources["body"]))
    face_base_rgba = chroma_key_green(load_norm(sources["face_base"]))
    front_hair_rgba = chroma_key_green(load_norm(sources["front_hair"]))
    accessory_rgba = chroma_key_green(load_norm(sources["accessory"])) if sources.get("accessory") else None
    blink_a_rgba = chroma_key_green(load_norm(sources["blink_talk_a"]))
    happy_o_rgba = chroma_key_green(load_norm(sources["happy_talk_o"]))

    shifts = {}
    for name, im, roi, max_s in [
        ("face_base", face_base_rgba, (int(0.36 * TARGET_W), int(0.35 * TARGET_H), int(0.64 * TARGET_W), int(0.45 * TARGET_H)), 10),
        ("body", body_rgba, (int(0.28 * TARGET_W), int(0.50 * TARGET_H), int(0.72 * TARGET_W), int(0.90 * TARGET_H)), 10),
        ("front_hair", front_hair_rgba, (int(0.24 * TARGET_W), int(0.14 * TARGET_H), int(0.76 * TARGET_W), int(0.32 * TARGET_H)), 10),
        ("blink_talk_a", blink_a_rgba, (int(0.28 * TARGET_W), int(0.52 * TARGET_H), int(0.72 * TARGET_W), int(0.82 * TARGET_H)), 8),
        ("happy_talk_o", happy_o_rgba, (int(0.28 * TARGET_W), int(0.52 * TARGET_H), int(0.72 * TARGET_W), int(0.82 * TARGET_H)), 8),
    ]:
        dx, dy = find_best_shift(master_rgba, im, roi, max_shift=max_s)
        shifts[name] = (dx, dy)
        shifted = shift_image(im, dx, dy)
        if name == "face_base":
            face_base_rgba = shifted
        elif name == "body":
            body_rgba = shifted
        elif name == "front_hair":
            front_hair_rgba = shifted
        elif name == "blink_talk_a":
            blink_a_rgba = shifted
        elif name == "happy_talk_o":
            happy_o_rgba = shifted

    if accessory_rgba is not None:
        dx, dy = find_best_shift(master_rgba, accessory_rgba, (int(0.22 * TARGET_W), int(0.08 * TARGET_H), int(0.78 * TARGET_W), int(0.28 * TARGET_H)), 10)
        shifts["accessory"] = (dx, dy)
        accessory_rgba = shift_image(accessory_rgba, dx, dy)

    m_px = master_rgba.load()
    fb_px = face_base_rgba.load()
    fh_px = front_hair_rgba.load()
    ba_px = blink_a_rgba.load()
    ho_px = happy_o_rgba.load()

    fb_box = alpha_bbox(face_base_rgba) or (int(0.32 * TARGET_W), int(0.16 * TARGET_H), int(0.68 * TARGET_W), int(0.46 * TARGET_H))
    fx0, fy0, fx1, fy1 = fb_box
    fw = fx1 - fx0
    fh_h = fy1 - fy0
    fcx = (fx0 + fx1) * 0.5

    eye_y0 = int(fy0 + fh_h * 0.44)
    eye_y1 = int(fy0 + fh_h * 0.74)
    eye_x0 = int(fx0 + fw * 0.08)
    eye_x1 = int(fx1 - fw * 0.08)
    brow_y0 = int(fy0 + fh_h * 0.28)
    brow_y1 = int(fy0 + fh_h * 0.50)
    mouth_y0 = int(fy0 + fh_h * 0.72)
    mouth_y1 = int(fy0 + fh_h * 0.95)
    mouth_x0 = int(fcx - fw * 0.23)
    mouth_x1 = int(fcx + fw * 0.23)

    def is_solid_front_hair(x, y):
        return fh_px[x, y][3] > 210

    eye_whites_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    irises_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    lashes_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    brows_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    eyes_closed_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    eyes_happy_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    mouth_x_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    mouth_a_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))
    mouth_o_im = Image.new("RGBA", (TARGET_W, TARGET_H), (0, 0, 0, 0))

    ew_px = eye_whites_im.load()
    ir_px = irises_im.load()
    la_px = lashes_im.load()
    br_px = brows_im.load()
    eh_px = eyes_happy_im.load()
    mx_px = mouth_x_im.load()
    ma_px = mouth_a_im.load()
    mo_px = mouth_o_im.load()

    eye_side_boxes = [
        (int(fcx - fw * 0.43), int(fcx - fw * 0.08)),
        (int(fcx + fw * 0.08), int(fcx + fw * 0.43)),
    ]

    # Color-agnostic symmetric iris center detector (works for ANY eye color: brown, amber, teal, blue, violet!)
    side_iris_centers = []
    for side, (sx0, sx1) in enumerate(eye_side_boxes):
        ixs, iys = [], []
        for y in range(eye_y0 + int(fh_h * 0.07), eye_y1 - 4):
            for x in range(sx0, sx1):
                if is_solid_front_hair(x, y) or fb_px[x, y][3] < 180 or m_px[x, y][3] < 180:
                    continue
                mc = m_px[x, y]
                fc = fb_px[x, y]
                d = rgb_dist(mc, fc)
                if d < 52:
                    continue
                r, g, b, _ = mc
                lum = 0.299 * r + 0.587 * g + 0.114 * b
                sat = max(r, g, b) - min(r, g, b)
                # Exclude white sclera (lum > 190 & sat < 35) and skin-like pixels; collect true dark/colored iris core
                if lum < 188 and (sat > 24 or lum < 120):
                    ixs.append(x)
                    iys.append(y)
        if len(ixs) >= 24:
            ixs.sort()
            iys.sort()
            # Use lower 80% of vertical range so upper eyelash arch doesn't pull iris center upward
            y_lo = iys[int(len(iys) * 0.22)]
            y_hi = iys[int(len(iys) * 0.96)]
            x_lo = ixs[int(len(ixs) * 0.14)]
            x_hi = ixs[int(len(ixs) * 0.86)]
            icx = (x_lo + x_hi) * 0.5
            icy = (y_lo + y_hi) * 0.5
        else:
            icx = fcx - fw * 0.24 if side == 0 else fcx + fw * 0.24
            icy = fy0 + fh_h * 0.62
        side_iris_centers.append((icx, icy))

    shared_icy = (side_iris_centers[0][1] + side_iris_centers[1][1]) * 0.5
    shared_irx = fw * 0.088
    shared_iry = fh_h * 0.068
    iris_half_dist = abs(side_iris_centers[1][0] - side_iris_centers[0][0]) * 0.5
    iris_ellipses = [
        (fcx - iris_half_dist + 0.8, shared_icy, shared_irx, shared_iry),
        (fcx + iris_half_dist - 0.8, shared_icy, shared_irx, shared_iry),
    ]

    for side, ((sx0, sx1), (icx, icy, irx, iry)) in enumerate(zip(eye_side_boxes, iris_ellipses)):
        sock_cx = icx + (-2.0 if side == 0 else 2.0)
        sock_cy = icy - 3.0
        sock_rx = irx * 2.15
        sock_ry = iry * 1.72

        upper_lash_bottom = {}
        for x in range(int(sock_cx - sock_rx), int(sock_cx + sock_rx) + 1):
            if not (sx0 <= x < sx1):
                continue
            dark_ys = []
            for y in range(int(icy - iry * 1.45), int(icy - iry * 0.22)):
                if not (eye_y0 <= y < eye_y1) or is_solid_front_hair(x, y):
                    continue
                r, g, b, _ = m_px[x, y]
                lum = 0.299 * r + 0.587 * g + 0.114 * b
                if lum < 105 and rgb_dist(m_px[x, y], fb_px[x, y]) > 35:
                    dark_ys.append(y)
            if dark_ys:
                run_end = dark_ys[0]
                for yy in dark_ys[1:]:
                    if yy <= run_end + 3:
                        run_end = yy
                    else:
                        break
                upper_lash_bottom[x] = run_end

        for y in range(int(icy - iry - 2), int(icy + iry + 3)):
            if not (eye_y0 <= y < eye_y1):
                continue
            for x in range(int(icx - irx - 2), int(icx + irx + 3)):
                if not (sx0 <= x < sx1) or is_solid_front_hair(x, y):
                    continue
                nd = ((x - icx) / irx) ** 2 + ((y - icy) / iry) ** 2
                if nd <= 1.0:
                    ulb = upper_lash_bottom.get(x, int(icy - iry * 0.85))
                    if y <= ulb:
                        continue
                    mc = m_px[x, y]
                    r, g, b, _ = mc
                    lum = 0.299 * r + 0.587 * g + 0.114 * b
                    sat = max(r, g, b) - min(r, g, b)
                    if lum > 195 and sat < 38 and nd > 0.58:
                        continue
                    if lum > 225 and sat < 22 and nd > 0.48:
                        continue
                    edge_a = 255 if nd <= 0.96 else int(round(255 * max(0.0, (1.0 - nd) / 0.04)))
                    ir_px[x, y] = (r, g, b, edge_a)

        opening = set()
        bq = deque()
        seed_x, seed_y = int(round(icx)), int(round(icy + 2))
        opening.add((seed_x, seed_y))
        bq.append((seed_x, seed_y))
        while bq:
            cx, cy = bq.popleft()
            for nx, ny in ((cx - 1, cy), (cx + 1, cy), (cx, cy - 1), (cx, cy + 1)):
                if (nx, ny) in opening:
                    continue
                if not (sx0 <= nx < sx1 and eye_y0 <= ny < eye_y1):
                    continue
                if ((nx - sock_cx) / (sock_rx * 0.86)) ** 2 + ((ny - (icy + 1.0)) / (iry * 1.08)) ** 2 > 1.0:
                    continue
                ulb = upper_lash_bottom.get(nx)
                if ulb is not None and ny < ulb:
                    continue
                if ulb is None and ny < icy - iry * 0.78:
                    continue
                if ny > icy + iry * 1.02 or is_solid_front_hair(nx, ny):
                    continue
                if ir_px[nx, ny][3] >= 128:
                    opening.add((nx, ny))
                    bq.append((nx, ny))
                    continue
                mc = m_px[nx, ny]
                fc = fb_px[nx, ny]
                r, g, b, _ = mc
                lum = 0.299 * r + 0.587 * g + 0.114 * b
                sat = max(r, g, b) - min(r, g, b)
                d = rgb_dist(mc, fc)
                if d < 22 or lum < 115:
                    continue
                if r > 224 and g > 175 and (r - b) > 22:
                    continue
                if sat < 68:
                    opening.add((nx, ny))
                    bq.append((nx, ny))

        for x, y in opening:
            ulb = upper_lash_bottom.get(x, int(icy - iry * 0.85))
            if ir_px[x, y][3] >= 128:
                ew_px[x, y] = (212, 206, 224, 255) if y <= ulb + 5 else (248, 246, 251, 255)
            else:
                r, g, b, _ = m_px[x, y]
                ew_px[x, y] = (r, g, b, 255)

        for y in range(int(sock_cy - sock_ry), int(sock_cy + sock_ry) + 1):
            if not (eye_y0 <= y < eye_y1):
                continue
            for x in range(int(sock_cx - sock_rx), int(sock_cx + sock_rx) + 1):
                if not (sx0 <= x < sx1):
                    continue
                if ((x - sock_cx) / sock_rx) ** 2 + ((y - sock_cy) / sock_ry) ** 2 > 1.0:
                    continue
                if (x, y) in opening and ir_px[x, y][3] == 0:
                    continue
                if is_solid_front_hair(x, y) or fb_px[x, y][3] < 200 or m_px[x, y][3] < 200:
                    continue
                ulb = upper_lash_bottom.get(x, int(icy - iry * 0.85))
                if y < ulb - 3:
                    hit_hair = False
                    for dy_h in range(-2, 3):
                        for dx_h in range(-2, 3):
                            nx_h, ny_h = x + dx_h, y + dy_h
                            if 0 <= nx_h < TARGET_W and 0 <= ny_h < TARGET_H and fh_px[nx_h, ny_h][3] > 40:
                                hit_hair = True
                                break
                        if hit_hair:
                            break
                    if hit_hair:
                        continue
                mc = m_px[x, y]
                fc = fb_px[x, y]
                r, g, b, _ = mc
                lum = 0.299 * r + 0.587 * g + 0.114 * b
                d = rgb_dist(mc, fc)
                if y <= ulb + 1:
                    if (x, y) in opening:
                        if lum < 125 and d > 30:
                            la_px[x, y] = (r, g, b, 255)
                    elif d > 26 and lum < 185:
                        alpha = 255 if d >= 52 else int(round(255 * (d - 26) / 26.0))
                        la_px[x, y] = (r, g, b, alpha)
                elif (x, y) not in opening and d > 24 and lum < 190:
                    alpha = 255 if d >= 48 else int(round(255 * (d - 24) / 24.0))
                    la_px[x, y] = (r, g, b, alpha)

    for y in range(brow_y0, min(brow_y1, int(shared_icy - shared_iry * 1.75))):
        for x in range(eye_x0, eye_x1):
            if abs(x - fcx) < fw * 0.11 or fh_px[x, y][3] > 60 or fb_px[x, y][3] < 200:
                continue
            mc = m_px[x, y]
            fc = fb_px[x, y]
            d = rgb_dist(mc, fc)
            lum = 0.299 * mc[0] + 0.587 * mc[1] + 0.114 * mc[2]
            if d > 40 and lum < 135:
                br_px[x, y] = (mc[0], mc[1], mc[2], int(min(255, max(0, (140 - lum) * 4.5))))

    remove_tiny_specks(lashes_im, min_pixels=18)
    remove_tiny_specks(brows_im, min_pixels=16)

    def extract_diff_band(src_px, dst_px, x0, y0, x1, y1, skip_center_ratio=0.0, dist_thresh=24, skip_front_hair=True, max_lum=255):
        for y in range(y0, y1):
            for x in range(x0, x1):
                if skip_center_ratio > 0 and abs(x - fcx) < fw * skip_center_ratio:
                    continue
                if skip_front_hair and is_solid_front_hair(x, y):
                    continue
                if fb_px[x, y][3] < 200 or src_px[x, y][3] < 200:
                    continue
                sc = src_px[x, y]
                lum = 0.299 * sc[0] + 0.587 * sc[1] + 0.114 * sc[2]
                if lum > max_lum:
                    continue
                d = rgb_dist(sc, fb_px[x, y])
                if d > dist_thresh:
                    dst_px[x, y] = (sc[0], sc[1], sc[2], int(min(255, max(0, (d - dist_thresh + 6) * 5.5))))

    # 4x supersampled relaxed downward-curving closed blink lashes (⌣ ⌣)
    SS = 4
    blink_hi = Image.new("RGBA", (TARGET_W * SS, TARGET_H * SS), (0, 0, 0, 0))
    bdraw = ImageDraw.Draw(blink_hi)
    ink_col = tuple(spec.get("blinkInkRgba", [48, 36, 56, 255]))
    lid_crease_col = (140, 108, 120, 145)
    for idx_s, (icx, icy, irx, iry) in enumerate(iris_ellipses):
        w_span = irx * 1.40
        cy = icy + iry * 0.12
        pts = []
        for k in range(33):
            t = (k / 32.0) * 2.0 - 1.0
            px_x = icx + t * w_span
            bow = (1.0 - t * t) * (iry * 0.26)
            outer_flick = 0.0
            if (idx_s == 0 and t < -0.78) or (idx_s == 1 and t > 0.78):
                outer_flick = -abs(t - (-0.78 if idx_s == 0 else 0.78)) * iry * 0.34
            pts.append((px_x * SS, (cy + bow + outer_flick) * SS))
        for k in range(len(pts) - 1):
            t_mid = ((k + 0.5) / (len(pts) - 1)) * 2.0 - 1.0
            thick = max(2, int(round((4.6 - 2.1 * abs(t_mid)) * SS)))
            bdraw.line([pts[k], pts[k + 1]], fill=ink_col, width=thick, joint="curve")
        crease_pts = [
            ((icx + ((k / 20.0) * 1.4 - 0.7) * w_span) * SS,
             (cy - iry * 0.28 + (1.0 - (((k / 20.0) * 1.4 - 0.7) / 0.7) ** 2) * (iry * 0.08)) * SS)
            for k in range(21)
        ]
        bdraw.line(crease_pts, fill=lid_crease_col, width=max(1, int(1.3 * SS)))
    eyes_closed_im = blink_hi.resize((TARGET_W, TARGET_H), Image.Resampling.LANCZOS)

    extract_diff_band(ho_px, eh_px, eye_x0, int(shared_icy - shared_iry * 1.85), eye_x1, int(shared_icy + shared_iry * 1.15), skip_center_ratio=0.11, dist_thresh=28, max_lum=165)
    remove_tiny_specks(eyes_happy_im, min_pixels=14)
    extract_diff_band(m_px, mx_px, mouth_x0, mouth_y0, mouth_x1, mouth_y1, dist_thresh=22, skip_front_hair=False)
    extract_diff_band(ba_px, ma_px, mouth_x0, mouth_y0, mouth_x1, mouth_y1, dist_thresh=22, skip_front_hair=False)
    extract_diff_band(ho_px, mo_px, mouth_x0, mouth_y0, mouth_x1, mouth_y1, dist_thresh=22, skip_front_hair=False)

    layers = {
        "back_hair": back_hair_rgba,
        "body": body_rgba,
        "face_base": face_base_rgba,
        "eye_whites": eye_whites_im,
        "irises": irises_im,
        "lashes": lashes_im,
        "eyes_closed": eyes_closed_im,
        "eyes_happy": eyes_happy_im,
        "brows": brows_im,
        "mouth_X": mouth_x_im,
        "mouth_A": mouth_a_im,
        "mouth_O": mouth_o_im,
        "front_hair": front_hair_rgba,
    }
    if accessory_rgba is not None:
        layers["accessory"] = accessory_rgba

    master_rgba.save(os.path.join(puppet_out, "master.png"), optimize=True)
    layer_stats = {}
    for name, im in layers.items():
        out_p = os.path.join(rig_out, f"{name}.png")
        im.save(out_p, optimize=True)
        layer_stats[name] = {"bbox": alpha_bbox(im), "kb": round(os.path.getsize(out_p) / 1024, 1)}

    head_c = [round((fb_box[0] + fb_box[2]) * 0.5 / TARGET_W, 4), round((fb_box[1] + fb_box[3]) * 0.5 / TARGET_H, 4)]
    face_r = round(((fb_box[2] - fb_box[0]) * 0.5) / TARGET_W, 4)
    bd_box = layer_stats["body"]["bbox"] or (150, 460, 620, 1020)
    neck_c = [head_c[0], round((bd_box[1] + (bd_box[3] - bd_box[1]) * 0.05) / TARGET_H, 4)]
    waist_c = [head_c[0], round((bd_box[3] - (bd_box[3] - bd_box[1]) * 0.24) / TARGET_H, 4)]
    eye_l = [round(iris_ellipses[0][0] / TARGET_W, 4), round(iris_ellipses[0][1] / TARGET_H, 4)]
    eye_r = [round(iris_ellipses[1][0] / TARGET_W, 4), round(iris_ellipses[1][1] / TARGET_H, 4)]
    mx_box = layer_stats["mouth_X"]["bbox"] or (350, 395, 418, 415)
    mouth_anchor = {
        "x": round((mx_box[0] + mx_box[2]) * 0.5 / TARGET_W, 4),
        "y": round((mx_box[1] + mx_box[3]) * 0.5 / TARGET_H, 4),
        "w": round(max(0.05, (mx_box[2] - mx_box[0]) / TARGET_W), 4),
    }

    parts_list = [
        {"id": "back_hair", "label": "后发层", "src": "rig/back_hair.png", "role": "back_hair", "z": 10, "depth": -0.35, "spring": 0.85, "visible": True},
        {"id": "body", "label": "身体与服饰", "src": "rig/body.png", "role": "body", "z": 20, "depth": 0.0, "spring": 0.08, "visible": True},
        {"id": "face_base", "label": "基础脸型", "src": "rig/face_base.png", "role": "face_base", "z": 30, "depth": 0.35, "spring": 0.0, "visible": True},
        {"id": "eye_whites", "label": "眼白底盘", "src": "rig/eye_whites.png", "role": "eye_white", "z": 40, "depth": 0.52, "spring": 0.0, "visible": True},
        {"id": "irises", "label": "虹膜层", "src": "rig/irises.png", "role": "iris", "z": 45, "depth": 0.62, "spring": 0.0, "clipTo": "eye_whites", "visible": True},
        {"id": "lashes", "label": "睫毛与眼框", "src": "rig/lashes.png", "role": "lash", "z": 50, "depth": 0.58, "spring": 0.0, "visible": True},
        {"id": "eyes_closed", "label": "闭眼表情", "src": "rig/eyes_closed.png", "role": "eyes_closed", "z": 52, "depth": 0.58, "spring": 0.0, "visible": True},
        {"id": "eyes_happy", "label": "笑眼表情", "src": "rig/eyes_happy.png", "role": "eyes_happy", "z": 53, "depth": 0.58, "spring": 0.0, "visible": True},
        {"id": "brows", "label": "眉毛层", "src": "rig/brows.png", "role": "brow", "z": 56, "depth": 0.62, "spring": 0.0, "visible": True},
        {"id": "mouth_X", "label": "闭口 (X)", "src": "rig/mouth_X.png", "role": "mouth", "viseme": "X", "z": 60, "depth": 0.64, "spring": 0.0, "visible": True},
        {"id": "mouth_A", "label": "开口 (A)", "src": "rig/mouth_A.png", "role": "mouth", "viseme": "A", "z": 61, "depth": 0.64, "spring": 0.0, "visible": True},
        {"id": "mouth_O", "label": "圆唇 (O)", "src": "rig/mouth_O.png", "role": "mouth", "viseme": "O", "z": 62, "depth": 0.64, "spring": 0.0, "visible": True},
        {"id": "front_hair", "label": "前刘海与侧发", "src": "rig/front_hair.png", "role": "front_hair", "z": 75, "depth": 0.90, "spring": 0.95, "visible": True},
    ]
    if accessory_rgba is not None:
        parts_list.append({"id": "accessory", "label": "头饰与配饰", "src": "rig/accessory.png", "role": "accessory", "z": 85, "depth": 1.0, "spring": 0.45, "visible": True})

    manifest = {
        "version": 1,
        "name": f"{display_name} · 官方精调 2.5D 成品形象",
        "rigMode": "layered",
        "width": TARGET_W,
        "height": TARGET_H,
        "master": "master.png",
        "pivots": {"head": head_c, "neck": neck_c, "waist": waist_c, "faceRadius": face_r},
        "eyes": {"l": eye_l, "r": eye_r, "size": 0.058},
        "mouth": mouth_anchor,
        "physics": {"hairStiffness": 175, "hairDamping": 13, "breathAmp": 0.013, "breathHz": 0.28, "windAmp": 0.20},
        "parts": parts_list,
    }
    with open(os.path.join(puppet_out, "puppet.json"), "w", encoding="utf-8") as f:
        json.dump(manifest, f, ensure_ascii=False, indent=2)

    # Diagnostic composites & 2x zoomed eye QA gate
    def comp_names(names):
        cv = Image.new("RGBA", (TARGET_W, TARGET_H), (247, 246, 243, 255))
        for n in names:
            if n in layers:
                cv.alpha_composite(layers[n])
        return cv

    rest_c = comp_names(["back_hair", "body", "face_base", "eye_whites", "irises", "lashes", "brows", "mouth_X", "front_hair", "accessory"])
    happy_c = comp_names(["back_hair", "body", "face_base", "eyes_happy", "brows", "mouth_A", "front_hair", "accessory"])
    blink_c = comp_names(["back_hair", "body", "face_base", "eyes_closed", "brows", "mouth_O", "front_hair", "accessory"])
    m_bg = Image.new("RGBA", (TARGET_W, TARGET_H), (247, 246, 243, 255))
    m_bg.alpha_composite(master_rgba)

    trio = Image.new("RGB", (384 * 3 + 32, 512 + 48), (247, 246, 243))
    for idx, im in enumerate([rest_c, happy_c, blink_c]):
        trio.paste(im.resize((384, 512), Image.Resampling.LANCZOS).convert("RGB"), (8 + idx * 392, 36))
    trio_path = os.path.join(qa_out, f"{persona_id}_25d_composite_trio.png")
    trio.save(trio_path)

    crop_box = (max(0, int(fcx - 130)), max(0, int(shared_icy - 105)), min(TARGET_W, int(fcx + 130)), min(TARGET_H, int(shared_icy + 105)))
    cw, ch = crop_box[2] - crop_box[0], crop_box[3] - crop_box[1]
    closeup = Image.new("RGB", (cw * 4 + 24, ch * 2 + 24), (240, 240, 236))
    closeup.paste(m_bg.crop(crop_box).resize((cw * 2, ch * 2), Image.Resampling.NEAREST).convert("RGB"), (8, 12))
    closeup.paste(rest_c.crop(crop_box).resize((cw * 2, ch * 2), Image.Resampling.NEAREST).convert("RGB"), (16 + cw * 2, 12))
    closeup_path = os.path.join(qa_out, f"{persona_id}_eyes_closeup_qa.png")
    closeup.save(closeup_path)

    mpx, cpx = m_bg.load(), rest_c.load()
    eye_metrics = {}
    for side_label, (icx, icy, irx, iry) in zip(["leftEye", "rightEye"], iris_ellipses):
        x0, x1 = max(0, int(icx - irx * 1.85)), min(TARGET_W, int(icx + irx * 1.85))
        y0, y1 = max(0, int(icy - iry * 1.55)), min(TARGET_H, int(icy + iry * 1.15))
        tot, cnt, big = 0, 0, 0
        for y in range(y0, y1):
            for x in range(x0, x1):
                d = abs(mpx[x, y][0] - cpx[x, y][0]) + abs(mpx[x, y][1] - cpx[x, y][1]) + abs(mpx[x, y][2] - cpx[x, y][2])
                tot += d
                cnt += 1
                if d > 80:
                    big += 1
        eye_metrics[side_label] = {"meanL1": round(tot / max(1, cnt), 2), "bigMismatch": big}

    sticker_count = 0
    sticker_preview_path = ""
    if sources.get("stickers"):
        os.makedirs(sticker_out, exist_ok=True)
        sheet_rgba = chroma_key_green(Image.open(sources["stickers"]).convert("RGB"), interior_holes=True)
        sw, sh = sheet_rgba.size
        cell_w, cell_h = sw / 4.0, sh / 3.0
        sticker_meta = spec.get("stickerMeta") or DEFAULT_STICKER_META
        sticker_manifest = []
        preview_grid = Image.new("RGB", (4 * 220 + 5 * 14, 3 * 220 + 4 * 14), (247, 246, 243))
        for idx, entry in enumerate(sticker_meta[:12]):
            sid, label, category, tags, state = entry
            r_idx, c_idx = idx // 4, idx % 4
            cell = sheet_rgba.crop((int(round(c_idx * cell_w)), int(round(r_idx * cell_h)), int(round((c_idx + 1) * cell_w)), int(round((r_idx + 1) * cell_h))))
            bb = alpha_bbox(cell, min_a=28)
            crop = cell.crop(bb) if bb else cell
            scale = min(284.0 / max(1, crop.size[0]), 284.0 / max(1, crop.size[1]))
            nw, nh = max(1, int(round(crop.size[0] * scale))), max(1, int(round(crop.size[1] * scale)))
            resized = crop.resize((nw, nh), Image.Resampling.LANCZOS)
            tile = Image.new("RGBA", (320, 320), (0, 0, 0, 0))
            tile.paste(resized, ((320 - nw) // 2, (320 - nh) // 2), resized)
            out_file = os.path.join(sticker_out, f"{sid}.png")
            tile.save(out_file, optimize=True)
            sticker_manifest.append({
                "id": f"{persona_id}-{sid}",
                "file": f"/stickers/{persona_id}/{sid}.png",
                "label": label,
                "category": category,
                "tags": tags,
                "presenceState": state,
                "bytes": os.path.getsize(out_file),
            })
            card = Image.new("RGBA", (220, 220), (255, 255, 255, 255))
            card.alpha_composite(tile.resize((200, 200), Image.Resampling.LANCZOS), (10, 10))
            preview_grid.paste(card.convert("RGB"), (14 + c_idx * 234, 14 + r_idx * 234))
        with open(os.path.join(sticker_out, "manifest.json"), "w", encoding="utf-8") as f:
            json.dump({"personaId": persona_id, "version": 1, "items": sticker_manifest}, f, ensure_ascii=False, indent=2)
        sticker_preview_path = os.path.join(qa_out, f"{persona_id}_12_stickers_preview.png")
        preview_grid.save(sticker_preview_path)
        sticker_count = len(sticker_manifest)

    return {
        "personaId": persona_id,
        "layerCount": len(layers),
        "shifts": shifts,
        "eyeMetrics": eye_metrics,
        "puppetOut": puppet_out,
        "stickerCount": sticker_count,
        "qaFiles": {"trio": trio_path, "closeup": closeup_path, "stickers": sticker_preview_path},
    }


def main():
    parser = argparse.ArgumentParser(description="Nisoo Offline 2.5D Character Foundry Pipeline")
    parser.add_argument("--spec", required=True, help="Path to character spec JSON")
    args = parser.parse_args()
    with open(args.spec, "r", encoding="utf-8") as f:
        spec = json.load(f)
    result = forge_character(spec)
    print(json.dumps(result, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
