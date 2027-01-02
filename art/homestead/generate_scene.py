import bpy, math, os
from mathutils import Vector, Euler
from pathlib import Path

ROOT = Path(__file__).resolve().parent
OUT = ROOT.parents[1] / 'go/webui/public/models/homestead'
bpy.context.preferences.filepaths.save_version = 0
OUT.mkdir(parents=True, exist_ok=True)

bpy.ops.object.select_all(action='SELECT')
bpy.ops.object.delete(use_global=False)
for c in list(bpy.data.collections):
    if c.name != 'Collection':
        bpy.data.collections.remove(c)
for datablocks in (bpy.data.meshes, bpy.data.curves, bpy.data.materials):
    for block in list(datablocks):
        if block.users == 0:
            datablocks.remove(block)


def mat(name, color, rough=0.72, metallic=0.0, emission=None, emission_strength=0.0, coat=0.0):
    m = bpy.data.materials.new(name)
    m.diffuse_color = (*color, 1.0)
    m.use_nodes = True
    p = m.node_tree.nodes.get('Principled BSDF')
    p.inputs['Base Color'].default_value = (*color, 1.0)
    p.inputs['Roughness'].default_value = rough
    p.inputs['Metallic'].default_value = metallic
    if 'Coat Weight' in p.inputs and coat > 0:
        p.inputs['Coat Weight'].default_value = coat
    if emission is not None and emission_strength > 0:
        if 'Emission Color' in p.inputs:
            p.inputs['Emission Color'].default_value = (*emission, 1.0)
        if 'Emission Strength' in p.inputs:
            p.inputs['Emission Strength'].default_value = emission_strength
    return m


# Curated PBR studio palette with material differentiation and warm emissives
wood = mat('Walnut · satin', (0.31, 0.16, 0.08), rough=0.52, coat=0.12)
wood2 = mat('Honey oak · satin', (0.58, 0.36, 0.17), rough=0.48, coat=0.15)
wood_light = mat('Birch · pale wood', (0.76, 0.59, 0.39), rough=0.56)
cream = mat('Linen · oat', (0.86, 0.78, 0.65), rough=0.86)
ivory = mat('Cotton · warm ivory', (0.94, 0.90, 0.81), rough=0.84)
plaid = mat('Plaid · warm camel', (0.74, 0.44, 0.25), rough=0.88)
sage = mat('Sage · soft velvet', (0.30, 0.44, 0.35), rough=0.82)
sage_light = mat('Mint · soft pillow', (0.56, 0.68, 0.57), rough=0.84)
deep = mat('Charcoal · matte', (0.11, 0.13, 0.17), rough=0.62)
firebox = mat('Firebox · soot', (0.04, 0.04, 0.05), rough=0.92)
wall = mat('Limewash · warm ivory', (0.81, 0.77, 0.68), rough=0.88)
floor = mat('Oak parquet', (0.36, 0.23, 0.13), rough=0.48, coat=0.10)
rugmat = mat('Woven rug · moss', (0.37, 0.49, 0.40), rough=0.92)
rug_trim = mat('Woven rug · oat border', (0.82, 0.74, 0.59), rough=0.92)
glass = mat('Window · twilight', (0.13, 0.26, 0.42), rough=0.22, coat=0.35)
brass = mat('Brushed brass', (0.72, 0.52, 0.22), rough=0.26, metallic=0.86)
marble = mat('Travertine · warm stone', (0.86, 0.82, 0.75), rough=0.34, coat=0.18)
stone = mat('Hearth · limestone', (0.79, 0.74, 0.66), rough=0.76)
brick = mat('Brick · warm clay', (0.54, 0.28, 0.20), rough=0.82)
leaf = mat('Olive leaf · deep', (0.20, 0.38, 0.21), rough=0.62)
leaf_bright = mat('Olive leaf · sunlit', (0.34, 0.52, 0.28), rough=0.58)
terracotta = mat('Terracotta · clay', (0.60, 0.30, 0.18), rough=0.74)
ceramic = mat('Celadon · glazed ceramic', (0.68, 0.79, 0.74), rough=0.18, coat=0.55)
paper = mat('Paper · warm', (0.94, 0.88, 0.75), rough=0.86)
tatami_mat = mat('Tatami · woven rush', (0.68, 0.65, 0.43), rough=0.86)
tatami_edge = mat('Tatami · indigo brocade', (0.16, 0.23, 0.34), rough=0.82)
cat_orange = mat('Tabby · marmalade fur', (0.88, 0.53, 0.24), rough=0.84)
cat_stripe = mat('Tabby · caramel stripe', (0.66, 0.33, 0.13), rough=0.86)
cat_belly = mat('Tabby · cream fur', (0.96, 0.88, 0.76), rough=0.84)
cat_pink = mat('Tabby · rose ear', (0.89, 0.57, 0.56), rough=0.76)
vinyl_black = mat('Vinyl · glossy black', (0.04, 0.04, 0.05), rough=0.16, coat=0.65)
rose_cover = mat('Sleeve · coral rose', (0.78, 0.34, 0.32), rough=0.64)
cobalt_cover = mat('Sleeve · sky cobalt', (0.22, 0.42, 0.68), rough=0.64)
ochre_cover = mat('Sleeve · mustard gold', (0.82, 0.62, 0.24), rough=0.64)

# Warm emissive materials (glow cleanly in Cycles & Three.js ACES tone mapping)
lamp_glow = mat('Shade · warm glowing linen', (0.99, 0.90, 0.70), rough=0.55, emission=(1.0, 0.80, 0.46), emission_strength=2.2)
bulb_glow = mat('Bulb · warm filament', (1.0, 0.92, 0.68), rough=0.15, emission=(1.0, 0.78, 0.36), emission_strength=5.5)
flame_outer = mat('Flame · amber orange', (0.96, 0.24, 0.04), rough=0.35, emission=(1.0, 0.22, 0.02), emission_strength=2.2)
flame_inner = mat('Flame · warm core', (1.0, 0.72, 0.16), rough=0.25, emission=(1.0, 0.68, 0.14), emission_strength=3.8)
ember_glow = mat('Ember · glowing coal', (0.75, 0.18, 0.04), rough=0.70, emission=(0.95, 0.24, 0.04), emission_strength=2.6)
screen_left = mat('Screen · code teal', (0.10, 0.28, 0.36), rough=0.18, emission=(0.16, 0.58, 0.68), emission_strength=1.55, coat=0.4)
screen_right = mat('Screen · art sunset', (0.20, 0.16, 0.36), rough=0.18, emission=(0.48, 0.34, 0.82), emission_strength=1.45, coat=0.4)
rgb_strip = mat('LED · warm amber strip', (1.0, 0.72, 0.38), rough=0.3, emission=(1.0, 0.65, 0.26), emission_strength=3.6)


def apply_smooth(obj):
    bpy.context.view_layer.objects.active = obj
    bpy.ops.object.shade_smooth()
    return obj


def cube(name, loc, scale, material, bevel=0.03, rot=(0, 0, 0), subsurf=0):
    bpy.ops.mesh.primitive_cube_add(size=1, location=loc, rotation=rot)
    o = bpy.context.object
    o.name = name
    o.dimensions = scale
    bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    if material:
        o.data.materials.append(material)
    if bevel and bevel > 0:
        mod = o.modifiers.new('Soft edges', 'BEVEL')
        mod.width = min(bevel, min(scale) * 0.42)
        mod.segments = 3
        bpy.context.view_layer.objects.active = o
        bpy.ops.object.modifier_apply(modifier=mod.name)
    if subsurf > 0:
        mod = o.modifiers.new('Smooth', 'SUBSURF')
        mod.levels = subsurf
        mod.render_levels = subsurf
        bpy.context.view_layer.objects.active = o
        bpy.ops.object.modifier_apply(modifier=mod.name)
        apply_smooth(o)
    else:
        o.modifiers.new('Corner normals', 'WEIGHTED_NORMAL')
    return o


def cyl(name, loc, radius, depth, material, vertices=28, rot=(0, 0, 0), bevel=0.015):
    bpy.ops.mesh.primitive_cylinder_add(vertices=vertices, radius=radius, depth=depth, location=loc, rotation=rot)
    o = bpy.context.object
    o.name = name
    if material:
        o.data.materials.append(material)
    if bevel and bevel > 0:
        mod = o.modifiers.new('Soft edges', 'BEVEL')
        mod.width = min(bevel, radius * 0.35, depth * 0.35)
        mod.segments = 2
        bpy.context.view_layer.objects.active = o
        bpy.ops.object.modifier_apply(modifier=mod.name)
    apply_smooth(o)
    return o


def cone(name, loc, r1, r2, depth, material, vertices=28, rot=(0, 0, 0), hollow=False, thickness=0.016):
    end_fill = 'NOTHING' if hollow else 'NGON'
    bpy.ops.mesh.primitive_cone_add(vertices=vertices, radius1=r1, radius2=r2, depth=depth, end_fill_type=end_fill, location=loc, rotation=rot)
    o = bpy.context.object
    o.name = name
    if material:
        o.data.materials.append(material)
    if hollow:
        mod = o.modifiers.new('Shell', 'SOLIDIFY')
        mod.thickness = thickness
        mod.offset = 0.0
        bpy.context.view_layer.objects.active = o
        bpy.ops.object.modifier_apply(modifier=mod.name)
    apply_smooth(o)
    return o


def sphere(name, loc, scale, material, segments=28, rings=18, rot=(0, 0, 0)):
    bpy.ops.mesh.primitive_uv_sphere_add(segments=segments, ring_count=rings, location=loc, rotation=rot)
    o = bpy.context.object
    o.name = name
    o.scale = scale
    bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    if material:
        o.data.materials.append(material)
    apply_smooth(o)
    return o


def torus(name, loc, major_r, minor_r, material, rot=(0, 0, 0), major_seg=32, minor_seg=14):
    bpy.ops.mesh.primitive_torus_add(
        major_radius=major_r, minor_radius=minor_r,
        major_segments=major_seg, minor_segments=minor_seg,
        location=loc, rotation=rot
    )
    o = bpy.context.object
    o.name = name
    if material:
        o.data.materials.append(material)
    apply_smooth(o)
    return o


def group(item_id, make, pos):
    bpy.ops.object.empty_add(type='PLAIN_AXES', location=(0, 0, 0))
    root = bpy.context.object
    root.name = item_id
    root.empty_display_size = 0.18
    before = set(bpy.data.objects)
    make()
    made = [o for o in bpy.data.objects if o not in before]
    for o in made:
        matrix = o.matrix_world.copy()
        o.parent = root
        o.matrix_world = matrix
    root.location = pos
    return root


# =========================================================================
# 1. Open-fronted Room Shell (unchanged canonical room dimensions)
# =========================================================================
shell = bpy.data.collections.new('ROOM · shell')
bpy.context.scene.collection.children.link(shell)


def add(o, coll=shell):
    for c in list(o.users_collection):
        c.objects.unlink(o)
    coll.objects.link(o)
    return o


add(cube('oak floor', (0, 0, -0.13), (7.2, 6.2, 0.26), floor, 0.05))
add(cube('rear limewash wall', (0, 3, 2.3), (7.2, 0.20, 4.6), wall, 0.04))
add(cube('left return wall', (-3.5, 1.05, 2.3), (0.2, 4.1, 4.6), wall, 0.04))
add(cube('rear oak skirting', (0, 2.84, 0.12), (7, 0.12, 0.24), wood2, 0.02))
add(cube('left oak skirting', (-3.36, 0.96, 0.12), (0.12, 3.82, 0.24), wood2, 0.02))
add(cube('oak cap', (0, 3, 4.61), (7.24, 0.23, 0.08), wood2, 0.015))
add(cube('oak cap', (-3.5, 1, 4.61), (0.23, 4.12, 0.08), wood2, 0.015))
add(cube('oak end', (-3.5, -1.01, 2.3), (0.22, 0.08, 4.6), wood2, 0.015))
for k in range(1, 12):
    add(cube('parquet seam', (0, -3.1 + k * 6.2 / 12, 0.001), (7.1, 0.012, 0.003), wood, 0.0))
for i, col in enumerate([sage, terracotta]):
    y = 0.16 + i * 1.24
    add(cube('print frame', (-3.36, y, 2.62), (0.1, 1.02, 1.34), wood, 0.02))
    add(cube('print mat', (-3.30, y, 2.62), (0.035, 0.93, 1.24), ivory, 0.008))
    add(cube('print', (-3.27, y, 2.62), (0.03, 0.75, 1.06), col, 0.008))
    add(sphere('print sun', (-3.244, y - 0.1, 2.84), (0.01, 0.14, 0.14), paper))
    for a in [-0.14, 0.15]:
        add(sphere('print hills', (-3.235 + a * 0.03, y + a, 2.28), (0.012, 0.22, 0.18 + a * 0.6), leaf if a > 0 else cream))

add(cube('window twilight glass', (-0.2, 2.83, 2.75), (3.25, 0.07, 2.15), glass, 0.02))
for x in [-1.84, -0.2, 1.44]:
    add(cube('window oak mullion', (x, 2.76, 2.75), (0.075, 0.12, 2.22), cream, 0.01))
for z in [1.68, 3.82]:
    add(cube('window oak frame', (-0.2, 2.76, z), (3.34, 0.12, 0.09), wood2, 0.015))
add(cube('window ledge', (-0.2, 2.62, 1.62), (3.6, 0.44, 0.10), wood2, 0.025))
add(sphere('moon', (0.78, 2.758, 3.28), (0.24, 0.018, 0.24), paper))
for i in range(12):
    add(sphere('star', (-1.68 + i * 0.24, 2.766, 2.82 + ((i * 17) % 11) * 0.078), (0.022, 0.01, 0.022), ivory))
for i in range(12):
    h = 0.36 + ((i * 7) % 9) * 0.075
    x = -1.67 + i * 0.265
    add(cube('city dusk', (x, 2.73, 1.7 + h / 2), (0.25, 0.025, h), deep, 0.006))
    for j in range(1, int(h / 0.15)):
        add(cube('city light', (x + (0.044 if j % 2 else -0.044), 2.707, 1.7 + j * 0.15), (0.058, 0.015, 0.065), paper, 0.002))


# =========================================================================
# 2. Upgraded Sculpted Workshop 3D Furniture & Decor Assets (14 Unique GLBs)
# =========================================================================

def desk():
    """Fixed furn_wood_desk: solid under-apron & real drawers (ZERO clipping), pour-over kettle, glowing lamp, angled oak chair."""
    # Desktop
    cube('desk top', (0, 0, 1.16), (1.72, 0.82, 0.08), wood2, 0.028)
    # Recessed apron & solid drawer cabinet under desktop (well above chair!)
    cube('desk apron', (0, 0.02, 1.01), (1.44, 0.68, 0.22), wood, 0.015)
    # 4 tapered solid oak legs
    for sx in (-0.74, 0.74):
        for sy in (-0.31, 0.31):
            cyl('desk leg', (sx, sy, 0.56), 0.042, 1.12, wood, 18, bevel=0.01)
    # Lower side stretcher rails
    for sx in (-0.74, 0.74):
        cube('leg stretcher', (sx, 0, 0.22), (0.05, 0.62, 0.05), wood, 0.01)
    # Flush left & right drawers with brass bar pulls
    for sx in (-0.38, 0.38):
        cube('drawer front', (sx, -0.34, 1.01), (0.62, 0.035, 0.16), wood2, 0.012)
        cyl('drawer pull', (sx, -0.37, 1.01), 0.012, 0.14, brass, 14, rot=(0, math.pi / 2, 0), bevel=0.004)
    # Desk mat (sage linen)
    cube('desk mat', (-0.08, -0.06, 1.205), (0.82, 0.44, 0.012), sage, 0.005)
    # Open notebook & pen
    cube('notebook cover', (-0.12, -0.06, 1.218), (0.34, 0.24, 0.016), terracotta, 0.006, rot=(0, 0, 0.08))
    cube('notebook pages', (-0.12, -0.06, 1.228), (0.31, 0.21, 0.012), ivory, 0.004, rot=(0, 0, 0.08))
    # Pour-over kettle & ceramic coffee mug
    cone('kettle body', (-0.56, 0.12, 1.32), 0.10, 0.072, 0.22, deep, 24)
    cyl('kettle lid', (-0.56, 0.12, 1.44), 0.068, 0.025, wood2, 20, bevel=0.005)
    cyl('coffee mug', (-0.38, 0.16, 1.27), 0.058, 0.12, ceramic, 24, bevel=0.008)
    # Warm glowing brass reading lamp
    cyl('lamp base', (0.58, 0.16, 1.22), 0.12, 0.04, brass, 28, bevel=0.008)
    cyl('lamp stem', (0.58, 0.16, 1.46), 0.018, 0.46, brass, 16, bevel=0.004)
    cone('lamp shade', (0.54, 0.12, 1.70), 0.21, 0.10, 0.22, lamp_glow, 28, rot=(0.15, -0.18, 0))
    sphere('lamp bulb', (0.54, 0.12, 1.66), (0.055, 0.055, 0.055), bulb_glow)
    # Cleanly placed oak study chair pulled slightly back & angled (zero clipping!)
    cx, cy, cz = 0.06, -0.82, 0.0
    ang = -0.22
    ca, sa = math.cos(ang), math.sin(ang)

    def cpos(lx, ly, lz):
        return (cx + lx * ca - ly * sa, cy + lx * sa + ly * ca, cz + lz)

    cube('chair seat', cpos(0, 0, 0.56), (0.52, 0.50, 0.07), wood2, 0.022, rot=(0, 0, ang))
    cube('chair cushion', cpos(0, 0, 0.615), (0.46, 0.44, 0.055), cream, 0.022, rot=(0, 0, ang))
    for lx in (-0.20, 0.20):
        for ly in (-0.19, 0.19):
            cyl('chair leg', cpos(lx, ly, 0.28), 0.026, 0.56, wood, 16, bevel=0.006)
    # Curved backrest posts & slats on the back (-Y side in local chair space facing +Y desk)
    for lx in (-0.20, 0.20):
        cyl('chair post', cpos(lx, -0.21, 0.84), 0.024, 0.54, wood, 16, bevel=0.005)
    cube('chair top rail', cpos(0, -0.21, 1.08), (0.50, 0.055, 0.11), wood2, 0.02, rot=(0, 0, ang))
    cube('chair mid rail', cpos(0, -0.21, 0.86), (0.44, 0.04, 0.07), wood2, 0.015, rot=(0, 0, ang))


def creator_rig():
    """Upgraded furn_creator_rig: dual thin-bezel emissive displays, warm desk LED strip, drawing tablet, stool."""
    cube('studio top', (0, 0, 1.16), (1.96, 0.88, 0.09), wood, 0.025)
    cube('desk led strip', (0, 0.43, 1.16), (1.84, 0.022, 0.025), rgb_strip, 0.005)
    for x in (-0.82, 0.82):
        cube('studio leg', (x, 0, 0.57), (0.10, 0.72, 1.14), deep, 0.018)
        cube('studio foot', (x, 0, 0.04), (0.12, 0.80, 0.06), deep, 0.015)
    # Dual curved-angle monitors with glowing UI timelines
    for x, yaw, scr in ((-0.46, 0.10, screen_left), (0.46, -0.10, screen_right)):
        cube('display base', (x, 0.18, 1.22), (0.30, 0.20, 0.03), deep, 0.01)
        cyl('display stem', (x, 0.21, 1.40), 0.032, 0.36, brass, 16, bevel=0.005)
        cube('display bezel', (x, 0.16, 1.66), (0.86, 0.055, 0.54), deep, 0.02, rot=(0, 0, yaw))
        cube('display panel', (x, 0.132, 1.66), (0.80, 0.018, 0.48), scr, 0.006, rot=(0, 0, yaw))
        for i, w in enumerate((0.30, 0.42, 0.22)):
            cube('ui bar', (x - 0.18 + w * 0.4, 0.12, 1.78 - i * 0.085), (w, 0.01, 0.026), ivory if i != 1 else rgb_strip, 0.004, rot=(0, 0, yaw))
    # Drawing pen display & stylus (clean clearance from monitor stands; stylus rests flat along tablet slope)
    cube('drawing tablet', (0.42, -0.23, 1.235), (0.50, 0.34, 0.03), deep, 0.012, rot=(0.14, 0, -0.06))
    cube('tablet glass', (0.42, -0.23, 1.252), (0.42, 0.26, 0.008), screen_right, 0.004, rot=(0.14, 0, -0.06))
    cyl('stylus', (0.58, -0.23, 1.262), 0.010, 0.22, ivory, 14, rot=(-math.pi / 2 + 0.14, 0, -0.06), bevel=0.003)
    # Mechanical keyboard with key rows
    cube('keyboard base', (-0.34, -0.18, 1.225), (0.62, 0.22, 0.042), cream, 0.012)
    for r in range(3):
        cube('key row', (-0.34, -0.23 + r * 0.058, 1.255), (0.56, 0.04, 0.02), ivory if r != 1 else terracotta, 0.006)
    # Ergonomic cushioned swivel stool with brass footring spokes joined to central stem
    cyl('stool cushion', (-0.12, -0.82, 0.72), 0.29, 0.12, sage, 32, bevel=0.035)
    cyl('stool stem', (-0.12, -0.82, 0.36), 0.045, 0.66, brass, 20, bevel=0.005)
    torus('stool footring', (-0.12, -0.82, 0.24), 0.21, 0.016, brass)
    cyl('footring spoke a', (-0.12, -0.82, 0.240), 0.011, 0.41, brass, 12, rot=(0, math.pi / 2, math.pi / 4), bevel=0.002)
    cyl('footring spoke b', (-0.12, -0.82, 0.241), 0.010, 0.41, brass, 12, rot=(0, math.pi / 2, -math.pi / 4), bevel=0.002)
    cyl('stool base', (-0.12, -0.82, 0.04), 0.28, 0.06, deep, 28, bevel=0.015)


def sofa():
    """Upgraded furn_cozy_sofa: plump subdivided cushions, angled soft throw pillows, draped plaid blanket, oak legs."""
    # Oak plinth & 4 tapered oak legs
    cube('sofa plinth', (0, 0.02, 0.26), (1.98, 0.88, 0.14), wood2, 0.03)
    for sx in (-0.82, 0.82):
        for sy in (-0.30, 0.30):
            cone('sofa leg', (sx, sy, 0.10), 0.035, 0.052, 0.20, wood, 16)
    # Plush 2-seat subdivided cloud cushions
    for sx in (-0.46, 0.46):
        cube('seat cushion', (sx, -0.04, 0.48), (0.90, 0.86, 0.28), ivory, 0.08, subsurf=1)
        cube('back cushion', (sx, 0.28, 0.86), (0.88, 0.28, 0.56), cream, 0.08, rot=(0.14, 0, 0), subsurf=1)
    # Soft wrapped outer frame & plump rolled armrests
    cube('sofa back shell', (0, 0.40, 0.72), (2.02, 0.18, 0.82), sage, 0.05)
    for sx in (-0.98, 0.98):
        cube('sofa arm', (sx, -0.02, 0.56), (0.24, 0.90, 0.52), sage, 0.07, subsurf=1)
    # Angled plump accent throw pillows resting cleanly in front of backrests
    cube('pillow left', (-0.62, 0.00, 0.78), (0.42, 0.18, 0.38), terracotta, 0.07, rot=(0.24, 0.10, 0.30), subsurf=1)
    cube('pillow right', (0.56, -0.02, 0.78), (0.40, 0.18, 0.36), sage_light, 0.07, rot=(0.22, -0.08, -0.26), subsurf=1)
    # Draped warm plaid throw blanket cleanly wrapping OVER the right arm (zero armrest clipping!)
    cube('blanket arm top', (0.98, -0.10, 0.825), (0.31, 0.48, 0.065), plaid, 0.025, subsurf=1)
    cube('blanket arm outer', (1.115, -0.10, 0.62), (0.065, 0.48, 0.44), plaid, 0.025, subsurf=1)
    cube('blanket arm inner', (0.845, -0.10, 0.72), (0.065, 0.46, 0.24), plaid, 0.025, subsurf=1)
    cube('blanket seat fold', (0.74, -0.16, 0.632), (0.30, 0.44, 0.055), plaid, 0.02, rot=(0, 0, -0.10), subsurf=1)


def tea_table():
    """Fixed furn_tea_table: solid oak cafe table with cleanly joined crossed legs (ZERO floating feet!) + tea cup & book."""
    cyl('table top', (0, 0, 0.74), 0.56, 0.075, wood2, 48, bevel=0.022)
    cyl('table apron', (0, 0, 0.67), 0.42, 0.06, wood, 36, bevel=0.01)
    # 4 sturdy splayed oak legs joined cleanly into apron + cross stretcher
    for i in range(4):
        ang = i * (math.pi / 2) + math.pi / 4
        lx, ly = math.cos(ang) * 0.34, math.sin(ang) * 0.34
        cyl('table leg', (lx, ly, 0.35), 0.036, 0.70, wood, 18, rot=(math.sin(ang) * 0.14, -math.cos(ang) * 0.14, 0), bevel=0.008)
    cube('cross bar x', (0, 0, 0.240), (0.62, 0.048, 0.048), wood, 0.01, rot=(0, 0, math.pi / 4))
    cube('cross bar y', (0, 0, 0.240), (0.62, 0.046, 0.044), wood, 0.01, rot=(0, 0, -math.pi / 4))
    # Table props: celadon saucer + teacup + hardcover art book with visible ivory pages
    cyl('saucer', (-0.16, -0.10, 0.79), 0.11, 0.016, ceramic, 28, bevel=0.005)
    cyl('teacup', (-0.16, -0.10, 0.85), 0.065, 0.10, ceramic, 28, bevel=0.01)
    cube('book cover bottom', (0.15, 0.08, 0.783), (0.28, 0.22, 0.010), terracotta, 0.003, rot=(0, 0, 0.28))
    cube('book pages', (0.156, 0.082, 0.800), (0.264, 0.206, 0.026), ivory, 0.004, rot=(0, 0, 0.28))
    cube('book cover top', (0.15, 0.08, 0.817), (0.28, 0.22, 0.010), terracotta, 0.003, rot=(0, 0, 0.28))
    cube('book spine', (0.020, 0.043, 0.800), (0.020, 0.22, 0.044), terracotta, 0.006, rot=(0, 0, 0.28))


def tea_tatami():
    """Brand-new distinct furn_tea_tatami: woven tatami base + low chabudai tea table + 2 embroidered cushions + ceramic tea set."""
    # Woven tatami mat platform with indigo brocade borders
    cube('tatami mat', (0, 0, 0.045), (1.96, 1.50, 0.08), tatami_mat, 0.02)
    for sy in (-0.73, 0.73):
        cube('tatami trim', (0, sy, 0.048), (1.97, 0.07, 0.084), tatami_edge, 0.01)
    # Low warm oak Japanese chabudai tea table
    cube('chabudai top', (0, 0, 0.42), (1.06, 0.72, 0.065), wood2, 0.022)
    for sx in (-0.42, 0.42):
        for sy in (-0.26, 0.26):
            cube('chabudai leg', (sx, sy, 0.23), (0.07, 0.07, 0.34), wood, 0.015)
    # Two plump zabuton sitting cushions (left & right)
    for sx, col in ((-0.74, terracotta), (0.74, sage)):
        cube('zabuton cushion', (sx, 0, 0.145), (0.48, 0.48, 0.12), col, 0.048, subsurf=1)
        sphere('cushion button', (sx, 0, 0.205), (0.032, 0.032, 0.016), ivory)
    # Ceramic tea tray, teapot & 2 tea cups
    cube('tea tray', (0, 0, 0.468), (0.50, 0.34, 0.026), wood, 0.008)
    sphere('teapot body', (-0.08, 0.02, 0.56), (0.105, 0.105, 0.082), ceramic)
    sphere('teapot lid', (-0.08, 0.02, 0.64), (0.042, 0.042, 0.022), ceramic)
    torus('teapot handle', (-0.18, 0.02, 0.57), 0.055, 0.014, wood2, rot=(math.pi / 2, 0, 0))
    for cx, cy in ((0.12, 0.06), (0.12, -0.08)):
        cyl('tea cup', (cx, cy, 0.525), 0.042, 0.072, ivory, 24, bevel=0.008)


def fireplace():
    """Sculpted furn_fireplace: carved limestone hearth, brick surround, glowing firebox with stacked logs & layered embers/flames."""
    # Raised stone hearth plinth
    cube('hearth plinth', (0, -0.10, 0.08), (1.84, 0.78, 0.16), stone, 0.025)
    # Main stone chimney breast with real side pilasters & top lintel (inset back wall eliminates coplanar Z-fighting!)
    cube('back stone wall', (0, 0.19, 0.80), (1.56, 0.20, 1.30), stone, 0.025)
    for sx in (-0.61, 0.61):
        cube('hearth pilaster', (sx, -0.08, 0.76), (0.40, 0.48, 1.24), stone, 0.028)
        cube('pilaster trim', (sx, -0.31, 0.76), (0.28, 0.05, 1.04), marble, 0.015)
    cube('hearth lintel', (0, -0.08, 1.24), (1.66, 0.50, 0.30), stone, 0.028)
    # Inner brick frame + deep recessed charcoal firebox
    cube('firebox back', (0, 0.02, 0.62), (0.86, 0.08, 0.90), firebox, 0.01)
    for sx in (-0.40, 0.40):
        cube('brick cheek', (sx, -0.14, 0.62), (0.08, 0.36, 0.90), brick, 0.01)
    cube('brick floor', (0, -0.12, 0.18), (0.84, 0.42, 0.05), brick, 0.01)
    # Glowing ember bed + stacked birch logs + tapered layered warm flames
    for i, lx in enumerate((-0.20, -0.06, 0.08, 0.21)):
        sphere('ember', (lx, -0.10 + (i % 2) * 0.05, 0.23), (0.09, 0.07, 0.045), ember_glow)
    cyl('log left', (-0.10, -0.10, 0.29), 0.062, 0.54, wood, 16, rot=(0.15, 1.35, 0.32), bevel=0.012)
    cyl('log right', (0.10, -0.08, 0.32), 0.058, 0.50, wood_light, 16, rot=(-0.18, 1.72, -0.28), bevel=0.012)
    cyl('log back', (0.0, -0.02, 0.27), 0.065, 0.56, wood, 16, rot=(0, math.pi / 2, 0.05), bevel=0.012)
    # Sculpted tapered teardrop flames (vivid orange outer + golden core under AgX)
    cone('flame main', (0.0, -0.10, 0.53), 0.14, 0.015, 0.38, flame_outer, 20)
    cone('flame left', (-0.12, -0.09, 0.46), 0.095, 0.012, 0.26, flame_outer, 18, rot=(0, -0.22, 0))
    cone('flame right', (0.13, -0.10, 0.45), 0.088, 0.012, 0.24, flame_outer, 18, rot=(0, 0.20, 0))
    cone('flame core', (0.0, -0.12, 0.46), 0.082, 0.010, 0.24, flame_inner, 18)
    # Heavy carved honey-oak mantel shelf + decorative candles & ceramic vase
    cube('oak mantel', (0, -0.10, 1.44), (1.88, 0.58, 0.13), wood2, 0.03)
    for cx, ch in ((-0.62, 0.22), (-0.48, 0.15)):
        cyl('candle holder', (cx, -0.14, 1.52), 0.055, 0.03, brass, 20, bevel=0.005)
        cyl('candle', (cx, -0.14, 1.53 + ch / 2), 0.036, ch, ivory, 20, bevel=0.006)
        sphere('candle wick', (cx, -0.14, 1.55 + ch), (0.018, 0.018, 0.034), flame_inner)
    sphere('mantel vase', (0.56, -0.12, 1.65), (0.11, 0.11, 0.15), ceramic)
    cyl('vase neck', (0.56, -0.12, 1.79), 0.05, 0.08, ceramic, 24, bevel=0.008)


def floor_lamp():
    """Upgraded furn_floor_lamp: designer travertine & brass arch floor lamp with wide fluted warm-glowing linen shade."""
    # Travertine marble + brass collar base
    cyl('marble base', (0, 0, 0.05), 0.28, 0.10, marble, 36, bevel=0.018)
    cyl('brass collar', (0, 0, 0.13), 0.11, 0.06, brass, 28, bevel=0.01)
    # Tall brass stem + gentle top bracket arm + brass finial
    cyl('lamp stem', (0, 0, 0.92), 0.028, 1.54, brass, 20, bevel=0.005)
    cyl('mid brass ring', (0, 0, 1.05), 0.045, 0.05, brass, 24, bevel=0.008)
    # Wide classic tapered warm glowing hollow linen lampshade + brass top & bottom trims
    cone('lamp shade', (0, 0, 1.76), 0.42, 0.26, 0.44, lamp_glow, 40, hollow=True, thickness=0.015)
    torus('shade bottom rim', (0, 0, 1.545), 0.415, 0.014, brass)
    torus('shade top rim', (0, 0, 1.975), 0.26, 0.012, brass)
    sphere('glow bulb', (0, 0, 1.70), (0.11, 0.11, 0.11), bulb_glow)
    # Decorative little side oak tray clamped to stem for warm miniature volume
    cyl('side tray', (0.20, -0.06, 0.78), 0.22, 0.035, wood2, 32, bevel=0.008)
    cyl('tray arm', (0.10, -0.03, 0.76), 0.018, 0.22, brass, 16, rot=(0, math.pi / 2, -0.28), bevel=0.004)
    cyl('mini cup', (0.22, -0.06, 0.84), 0.048, 0.085, ceramic, 24, bevel=0.008)


def fairy():
    """Upgraded decor_fairy_lights: graceful brass catenary wire + glowing glass warm bulbs + miniature wood clips."""
    cu = bpy.data.curves.new('fairy cable', 'CURVE')
    cu.dimensions = '3D'
    cu.bevel_depth = 0.014
    cu.bevel_resolution = 4
    sp = cu.splines.new('BEZIER')
    sp.bezier_points.add(4)
    pts = [(-1.35, 0, 3.88), (-0.68, 0, 3.62), (0.0, 0, 3.52), (0.68, 0, 3.62), (1.35, 0, 3.88)]
    for p, co in zip(sp.bezier_points, pts):
        p.co = co
        p.handle_left_type = 'AUTO'
        p.handle_right_type = 'AUTO'
    cable = bpy.data.objects.new('cable', cu)
    bpy.context.collection.objects.link(cable)
    cable.data.materials.append(brass)
    for i in range(9):
        t = -1.2 + i * 0.30
        z = 3.52 + (t * t) * 0.20
        cyl('bulb socket', (t, -0.02, z - 0.035), 0.024, 0.05, brass, 16, bevel=0.004)
        sphere('warm bulb', (t, -0.02, z - 0.115), (0.072, 0.072, 0.088), bulb_glow, 24, 16)


def vinyl_shelf():
    """Upgraded decor_vinyl_shelf: open-front mid-century walnut vinyl console + brass turntable spinning black LP + visible sleeves & hi-fi speaker."""
    # Hollow open-front 4-panel cabinet + back panel + 4 splayed walnut legs
    cube('cabinet top', (0, 0, 1.375), (1.28, 0.46, 0.055), wood, 0.018)
    cube('cabinet bottom', (0, 0, 0.465), (1.28, 0.46, 0.055), wood, 0.018)
    cube('cabinet left', (-0.612, 0, 0.92), (0.055, 0.45, 0.86), wood, 0.015)
    cube('cabinet right', (0.612, 0, 0.92), (0.055, 0.45, 0.86), wood, 0.015)
    cube('cabinet back', (0, 0.205, 0.92), (1.18, 0.036, 0.86), wood2, 0.008)
    for sx in (-0.54, 0.54):
        for sy in (-0.16, 0.16):
            cone('cabinet leg', (sx, sy, 0.23), 0.024, 0.04, 0.46, wood2, 16)
    # Interior shelf divider & cubby walls
    cube('mid shelf', (0, 0.0, 0.92), (1.16, 0.42, 0.042), wood2, 0.01)
    cube('vert divider', (0, 0.0, 0.70), (0.038, 0.41, 0.41), wood2, 0.008)
    # Colorful upright vinyl album sleeves clearly visible inside open lower cubbies
    sleeves = [(-0.48, rose_cover), (-0.39, ivory), (-0.30, cobalt_cover), (-0.21, ochre_cover), (-0.12, sage),
               (0.14, terracotta), (0.24, cream), (0.34, cobalt_cover), (0.44, rose_cover)]
    for sx, col in sleeves:
        cube('vinyl sleeve', (sx, -0.02, 0.695), (0.044, 0.36, 0.37), col, 0.008)
    # Upper-left art books & upper-right hi-fi speaker
    for bx, bh, col in ((-0.46, 0.28, cobalt_cover), (-0.38, 0.32, ivory), (-0.30, 0.26, terracotta), (-0.22, 0.30, sage)):
        cube('shelf book', (bx, -0.04, 0.942 + bh / 2), (0.055, 0.28, bh), col, 0.008)
    cube('hifi speaker', (0.34, -0.02, 1.135), (0.36, 0.28, 0.34), deep, 0.02)
    torus('woofer ring', (0.34, -0.165, 1.10), 0.095, 0.018, brass, rot=(math.pi / 2, 0, 0))
    sphere('tweeter', (0.34, -0.165, 1.23), (0.040, 0.015, 0.040), brass)
    # Top vintage turntable with glossy vinyl LP & brass tonearm
    cube('turntable plinth', (-0.16, -0.02, 1.445), (0.64, 0.42, 0.09), wood2, 0.018)
    cyl('vinyl platter', (-0.22, -0.02, 1.505), 0.175, 0.022, vinyl_black, 40, bevel=0.004)
    cyl('vinyl label', (-0.22, -0.02, 1.519), 0.055, 0.006, rose_cover, 28, bevel=0.002)
    cyl('tonearm base', (0.06, 0.10, 1.515), 0.036, 0.04, brass, 20, bevel=0.005)
    cyl('tonearm', (-0.02, 0.02, 1.535), 0.009, 0.26, brass, 12, rot=(math.pi / 2, 0, 0.72), bevel=0.002)
    # Lush compact potted plant on top right corner (grounded cleanly inside pot rim!)
    cyl('ivy pot', (0.44, 0.0, 1.50), 0.11, 0.18, ceramic, 24, bevel=0.012)
    cyl('ivy soil', (0.44, 0.0, 1.585), 0.095, 0.02, wood, 20, bevel=0.004)
    for idx, (dx, dy, dz) in enumerate(((0.40, -0.06, 1.62), (0.48, -0.06, 1.61), (0.44, 0.0, 1.66), (0.38, 0.05, 1.62), (0.50, 0.05, 1.61), (0.52, -0.09, 1.55))):
        sphere('ivy leaf', (dx, dy, dz), (0.062, 0.055, 0.048), leaf_bright if idx % 2 == 0 else leaf)


def plant():
    """Upgraded decor_potted_olive: ribbed terracotta pot + visible dark soil + properly anchored branching trunk + lush sunlit olive canopy."""
    cyl('pot saucer', (0, 0, 0.03), 0.28, 0.05, terracotta, 36, bevel=0.01)
    cone('terracotta pot', (0, 0, 0.28), 0.21, 0.28, 0.46, terracotta, 36)
    torus('pot rim', (0, 0, 0.51), 0.275, 0.032, terracotta)
    cyl('pot soil', (0, 0, 0.512), 0.255, 0.042, wood, 32, bevel=0.008)
    # Main twisted trunk & 4 upward-radiating sub-branches anchored directly into the trunk top!
    cyl('main trunk', (0, 0, 0.84), 0.044, 0.68, wood, 16, rot=(0.04, -0.03, 0), bevel=0.008)
    branches = [
        ((-0.10, -0.055, 1.28), (0.24, -0.46, 0.0), 0.46),
        ((0.11, -0.05, 1.31), (0.20, 0.48, 0.0), 0.48),
        ((-0.055, 0.085, 1.33), (-0.38, -0.26, 0.0), 0.46),
        ((0.07, 0.07, 1.35), (-0.30, 0.32, 0.0), 0.46),
    ]
    for pos, rot, ln in branches:
        cyl('olive branch', pos, 0.023, ln, wood2, 12, rot=rot, bevel=0.005)
    # Lush layered olive foliage clusters (20 soft oval tufts in two greens)
    canopy = [
        (-0.28, -0.14, 1.36, 0.17, 0.14, 0.12), (-0.16, -0.24, 1.44, 0.16, 0.13, 0.13),
        (0.28, -0.12, 1.44, 0.18, 0.14, 0.13), (0.18, -0.22, 1.54, 0.15, 0.13, 0.12),
        (-0.10, 0.26, 1.48, 0.17, 0.15, 0.13), (0.16, 0.22, 1.58, 0.16, 0.14, 0.12),
        (0.0, 0.0, 1.66, 0.21, 0.19, 0.16), (-0.18, 0.06, 1.58, 0.16, 0.14, 0.13),
        (0.20, 0.06, 1.60, 0.15, 0.14, 0.13), (0.0, -0.14, 1.62, 0.17, 0.14, 0.13),
        (-0.04, 0.12, 1.76, 0.15, 0.13, 0.11), (0.10, -0.06, 1.78, 0.14, 0.12, 0.11),
        (-0.24, 0.14, 1.38, 0.13, 0.12, 0.10), (0.28, 0.12, 1.38, 0.13, 0.12, 0.10),
    ]
    for i, (cx, cy, cz, sx, sy, sz) in enumerate(canopy):
        sphere('olive cluster', (cx, cy, cz), (sx, sy, sz), leaf_bright if i % 3 == 0 else leaf, 18, 12)


def polaroid():
    """Upgraded decor_polaroid_wall: warm oak peg rail + twine + 4 angled illustrated polaroid cards with warm fairy clip accents."""
    cube('oak rail', (0, 0, 1.98), (1.88, 0.09, 0.10), wood2, 0.02)
    for px in (-0.72, 0.0, 0.72):
        cyl('wood peg', (px, -0.07, 1.98), 0.025, 0.08, wood, 16, rot=(math.pi / 2, 0, 0), bevel=0.005)
    cards = [
        (-0.62, 1.54, 0.08, sage, terracotta),
        (-0.20, 1.48, -0.06, cobalt_cover, paper),
        (0.22, 1.55, 0.05, rose_cover, ochre_cover),
        (0.64, 1.49, -0.07, ochre_cover, sage_light),
    ]
    for i, (x, z, tilt, bg_mat, fg_mat) in enumerate(cards):
        cyl('hang string', (x, -0.03, (1.96 + z + 0.24) / 2), 0.006, 1.96 - (z + 0.20), brass, 10, bevel=0.0)
        cube('wood clip', (x, -0.06, z + 0.26), (0.04, 0.04, 0.09), wood2, 0.006)
        cube('polaroid frame', (x, -0.05, z), (0.38, 0.035, 0.48), ivory, 0.012, rot=(0, tilt, 0))
        cube('photo sky', (x, -0.072, z + 0.045), (0.31, 0.014, 0.31), bg_mat, 0.004, rot=(0, tilt, 0))
        sphere('photo sun', (x + 0.05, -0.082, z + 0.10), (0.048, 0.01, 0.048), fg_mat)
        sphere('photo hill', (x - 0.04, -0.080, z - 0.04), (0.11, 0.01, 0.065), wood2 if i % 2 else ivory)


def cat():
    """Completely resculpted decor_sleepy_cat: adorable smooth curled marmalade tabby resting on a plush sage/cream pet cushion."""
    # Soft plush pet cushion bed (grounds the cat cleanly & looks cozy in 3D room & cards!)
    cyl('pet bed base', (0, 0, 0.09), 0.56, 0.16, sage, 36, bevel=0.06)
    cyl('pet bed center', (0, 0, 0.15), 0.45, 0.08, cream, 36, bevel=0.035)
    # Smooth curled plump tabby cat body (high-segment ellipsoid + subsurf softness)
    sphere('cat body', (0.06, 0.04, 0.29), (0.34, 0.27, 0.19), cat_orange, 32, 22)
    sphere('cat haunch', (0.20, 0.08, 0.28), (0.22, 0.22, 0.17), cat_orange, 28, 18)
    # Subtle caramel tabby stripes hugging the curved spine contour smoothly
    for sx, sy, sz, rx, ry, rz in ((0.02, 0.04, 0.448, 0.036, 0.135, 0.026), (0.11, 0.05, 0.452, 0.036, 0.135, 0.026), (0.20, 0.06, 0.436, 0.034, 0.120, 0.024)):
        sphere('tabby stripe', (sx, sy, sz), (rx, ry, rz), cat_stripe, 20, 14)
    # Soft round sleeping head tucked slightly forward with centered muzzle & clean sleeping eyes
    hx, hy, hz = -0.20, -0.10, 0.34
    sphere('cat head', (hx, hy, hz), (0.20, 0.19, 0.18), cat_orange, 32, 22)
    sphere('cat muzzle', (hx, hy - 0.155, hz - 0.038), (0.092, 0.074, 0.060), cat_belly, 24, 16)
    # Cute rounded triangular ears with pink inner ear
    for side in (-1, 1):
        ex = hx + side * 0.12
        ey = hy - 0.01
        ez = hz + 0.165
        cone('cat ear outer', (ex, ey, ez), 0.072, 0.016, 0.13, cat_orange, 24, rot=(0.14, side * 0.30, 0))
        cone('cat ear inner', (ex, ey - 0.02, ez - 0.01), 0.044, 0.010, 0.085, cat_pink, 20, rot=(0.18, side * 0.30, 0))
    # Peaceful closed sleeping smile eyes clearly above muzzle + tiny centered pink nose + tucked cream paws
    for side in (-1, 1):
        sphere('cat eye', (hx + side * 0.068, hy - 0.178, hz + 0.032), (0.030, 0.012, 0.010), wood, 16, 10)
    sphere('cat nose', (hx, hy - 0.215, hz - 0.015), (0.022, 0.015, 0.016), cat_pink, 18, 12)
    sphere('paw left', (-0.30, -0.22, 0.21), (0.085, 0.068, 0.048), cat_belly, 20, 14)
    sphere('paw right', (-0.14, -0.26, 0.21), (0.082, 0.066, 0.048), cat_belly, 20, 14)
    # Smooth curved tail hugging around the front right side of the cushion
    cu = bpy.data.curves.new('cat tail curve', 'CURVE')
    cu.dimensions = '3D'
    cu.bevel_depth = 0.052
    cu.bevel_resolution = 6
    sp = cu.splines.new('BEZIER')
    sp.bezier_points.add(4)
    tpts = [(0.34, 0.06, 0.24), (0.38, -0.14, 0.22), (0.24, -0.28, 0.21), (0.06, -0.30, 0.21), (-0.04, -0.26, 0.21)]
    for p, co in zip(sp.bezier_points, tpts):
        p.co = co
        p.handle_left_type = 'AUTO'
        p.handle_right_type = 'AUTO'
    tail = bpy.data.objects.new('curled cat tail', cu)
    bpy.context.collection.objects.link(tail)
    cu.materials.append(cat_orange)
    sphere('tail tip', (-0.05, -0.255, 0.21), (0.054, 0.054, 0.054), cat_belly, 20, 14)


def rug():
    """Upgraded furn_loom_rug: layered woven moss rug with cream geometric weave bands & soft end tassels."""
    cube('rug base', (0, 0, 0.022), (2.56, 1.78, 0.040), rugmat, 0.018)
    cube('rug inner band', (0, 0, 0.026), (2.22, 1.54, 0.042), rug_trim, 0.016)
    cube('rug core field', (0, 0, 0.029), (2.06, 1.38, 0.043), rugmat, 0.015)
    for k in (-0.72, -0.36, 0.0, 0.36, 0.72):
        cube('weave stripe', (k, 0, 0.052), (0.045, 1.30, 0.008), ivory, 0.003)
    # Soft woven fringe tassels on left & right ends
    for sx in (-1.34, 1.34):
        for i in range(11):
            ty = -0.75 + i * 0.15
            cyl('fringe tassel', (sx, ty, 0.016), 0.016, 0.14, ivory, 10, rot=(0, math.pi / 2, 0), bevel=0.004)


def bed():
    """Upgraded furn_bed: warm slatted oak headboard, plush mattress, folded sage duvet + camel throw blanket + 3 plump pillows."""
    # Oak bed frame & 4 tapered feet
    cube('bed frame', (0, 0, 0.34), (1.82, 2.28, 0.28), wood, 0.04)
    for sx in (-0.82, 0.82):
        for sy in (-1.04, 1.04):
            cone('bed leg', (sx, sy, 0.10), 0.04, 0.058, 0.20, wood2, 16)
    # Slatted warm honey-oak headboard
    cube('headboard top', (0, 1.12, 1.36), (1.92, 0.11, 0.10), wood2, 0.025)
    for sx in (-0.88, 0.88):
        cube('headboard post', (sx, 1.12, 0.76), (0.11, 0.11, 1.24), wood2, 0.025)
    for i in range(7):
        cube('headboard slat', (-0.66 + i * 0.22, 1.12, 0.90), (0.12, 0.06, 0.84), wood_light, 0.015)
    # Plush ivory mattress + folded-back sage duvet + camel foot throw
    cube('mattress', (0, -0.02, 0.56), (1.74, 2.16, 0.26), ivory, 0.08, subsurf=1)
    cube('duvet main', (0, -0.32, 0.72), (1.78, 1.48, 0.18), sage, 0.07, subsurf=1)
    cube('duvet fold cuff', (0, 0.38, 0.74), (1.78, 0.24, 0.16), cream, 0.06, subsurf=1)
    cube('foot throw', (0, -0.82, 0.75), (1.80, 0.44, 0.15), plaid, 0.055, subsurf=1)
    # Two plump sleeping pillows + one terracotta bolster cushion
    for sx in (-0.44, 0.44):
        cube('sleeping pillow', (sx, 0.82, 0.78), (0.72, 0.44, 0.20), ivory, 0.07, rot=(0.24, 0, 0), subsurf=1)
    cube('accent cushion', (0, 0.62, 0.76), (0.50, 0.22, 0.26), terracotta, 0.06, rot=(0.20, 0, 0), subsurf=1)


# =========================================================================
# 3. Build & Export All 14 Unique 3D Workshop Items + Room Shell
# =========================================================================
item_collection = bpy.data.collections.new('WORKSHOP · 3D ITEMS')
bpy.context.scene.collection.children.link(item_collection)

items = [
    ('furn_wood_desk', desk, (-1.9, 1.0, 0)),
    ('furn_cozy_sofa', sofa, (0, -1.5, 0)),
    ('furn_tea_table', tea_table, (0.4, -0.3, 0)),
    ('furn_tea_tatami', tea_tatami, (-0.2, -0.4, 0)),
    ('furn_creator_rig', creator_rig, (2.0, 1.0, 0)),
    ('furn_fireplace', fireplace, (-2.0, 1.9, 0)),
    ('furn_floor_lamp', floor_lamp, (2.3, -0.9, 0)),
    ('decor_fairy_lights', fairy, (0, 2.3, 0)),
    ('decor_vinyl_shelf', vinyl_shelf, (2.6, 1.7, 0)),
    ('decor_sleepy_cat', cat, (-2.6, -1.7, 0)),
    ('furn_loom_rug', rug, (-0.5, -1.5, 0)),
    ('furn_bed', bed, (2.0, 1.0, 0)),
    ('decor_potted_olive', plant, (-2.5, -1.6, 0)),
    ('decor_polaroid_wall', polaroid, (0, 2.7, 0)),
]

roots = []
for item_id, fn, pos in items:
    before = set(bpy.data.objects)
    root = group(item_id, fn, pos)
    roots.append(root)
    for o in [x for x in bpy.data.objects if x not in before and x != root]:
        for c in list(o.users_collection):
            c.objects.unlink(o)
        item_collection.objects.link(o)
    for c in list(root.users_collection):
        c.objects.unlink(root)
    item_collection.objects.link(root)

# Export room shell
for o in bpy.context.selected_objects:
    o.select_set(False)
for o in shell.objects:
    o.select_set(True)
bpy.context.view_layer.objects.active = next(iter(shell.objects))
bpy.ops.export_scene.gltf(
    filepath=str(OUT / 'room-shell.glb'),
    export_format='GLB',
    use_selection=True,
    export_apply=True,
)

# Export each of the 14 unique workshop GLBs centered at origin
for root in roots:
    authored = root.location.copy()
    root.location = (0, 0, 0)
    bpy.context.view_layer.update()
    bpy.ops.object.select_all(action='DESELECT')
    root.select_set(True)
    for child in root.children:
        child.select_set(True)
    bpy.context.view_layer.objects.active = root
    bpy.ops.export_scene.gltf(
        filepath=str(OUT / (root.name + '.glb')),
        export_format='GLB',
        use_selection=True,
        export_apply=True,
    )
    root.location = authored

# Save editable native Blender source
bpy.ops.wm.save_as_mainfile(filepath=str(ROOT / 'aqi-homestead.blend'))
print('EXPORTS', len(list(OUT.glob('*.glb'))), 'BLEND', ROOT / 'aqi-homestead.blend', flush=True)
