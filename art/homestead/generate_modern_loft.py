import bpy
from pathlib import Path

ROOT = Path(__file__).resolve().parent
OUT = ROOT.parents[1] / "go/webui/public/models/homestead"
bpy.context.preferences.filepaths.save_version = 0
OUT.mkdir(parents=True, exist_ok=True)

bpy.ops.object.select_all(action="SELECT")
bpy.ops.object.delete(use_global=False)
for c in list(bpy.data.collections):
    if c.name != "Collection":
        bpy.data.collections.remove(c)


def mat(name, color, rough=0.68, metallic=0.0):
    m = bpy.data.materials.new(name)
    m.diffuse_color = (*color, 1.0)
    m.use_nodes = True
    p = m.node_tree.nodes.get("Principled BSDF")
    p.inputs["Base Color"].default_value = (*color, 1.0)
    p.inputs["Roughness"].default_value = rough
    p.inputs["Metallic"].default_value = metallic
    return m


terrazzo = mat("Modern Terrazzo Floor", (0.84, 0.83, 0.80), rough=0.42)
seam_mat = mat("Terrazzo Seam", (0.72, 0.71, 0.68), rough=0.55)
plaster = mat("Gallery Plaster Wall", (0.93, 0.92, 0.90), rough=0.76)
aluminum = mat("Anodized Charcoal Frame", (0.18, 0.20, 0.23), rough=0.35, metallic=0.65)
trim_oak = mat("Pale Ash Trim", (0.76, 0.68, 0.56), rough=0.52)
glass_sky = mat("Panoramic Sky Glass", (0.52, 0.71, 0.89), rough=0.22)
cove_light = mat("Cove Daylight Accent", (0.98, 0.96, 0.91), rough=0.20)
art_canvas = mat("Minimalist Canvas", (0.20, 0.30, 0.42), rough=0.65)


def cube(name, loc, scale, material, bevel=0.03):
    bpy.ops.mesh.primitive_cube_add(size=1, location=loc)
    o = bpy.context.object
    o.name = name
    o.dimensions = scale
    bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    if material:
        o.data.materials.append(material)
    if bevel:
        mod = o.modifiers.new("Bevel", "BEVEL")
        mod.width = bevel
        mod.segments = 2
        bpy.context.view_layer.objects.active = o
        bpy.ops.object.modifier_apply(modifier=mod.name)
    return o


shell = bpy.data.collections.new("ROOM_MODERN_LOFT")
bpy.context.scene.collection.children.link(shell)


def add(o):
    for c in list(o.users_collection):
        c.objects.unlink(o)
    shell.objects.link(o)
    return o


# Open-fronted modern loft matching room-shell.glb bounds (7.2 x 6.2 floor, 4.6 wall height)
add(cube("floor_terrazzo", (0, 0, -0.13), (7.2, 6.2, 0.26), terrazzo, 0.05))
for k in range(1, 6):
    add(cube(f"parquet_seam_{k}", (0, -3.1 + k * 6.2 / 6.0, 0.001), (7.1, 0.015, 0.003), seam_mat, 0.0))

add(cube("wall_rear_plaster", (0, 3.0, 2.3), (7.2, 0.20, 4.6), plaster, 0.03))
add(cube("wall_left_plaster", (-3.5, 1.05, 2.3), (0.20, 4.1, 4.6), plaster, 0.03))

# Slim ash trim caps & baseboards matching roomScene bounds regex (floor|wall|oak_cap|oak_end)
add(cube("oak_cap_rear", (0, 3.0, 4.61), (7.24, 0.23, 0.08), aluminum, 0.015))
add(cube("oak_cap_left", (-3.5, 1.0, 4.61), (0.23, 4.12, 0.08), aluminum, 0.015))
add(cube("oak_end_left", (-3.5, -1.01, 2.3), (0.22, 0.08, 4.6), aluminum, 0.015))
add(cube("baseboard_rear", (0, 2.86, 0.08), (7.0, 0.08, 0.16), trim_oak, 0.015))
add(cube("baseboard_left", (-3.37, 0.96, 0.08), (0.08, 3.82, 0.16), trim_oak, 0.015))

# Ceiling daylight cove strip along rear wall
add(cube("cove_strip", (0, 2.75, 4.38), (6.6, 0.16, 0.08), cove_light, 0.01))

# Panoramic floor-to-ceiling loft window on rear wall
add(cube("window_twilight_panoramic", (0.2, 2.84, 2.45), (4.6, 0.06, 3.35), glass_sky, 0.015))
for x in [-2.1, -0.55, 1.0, 2.5]:
    add(cube(f"window_mullion_{x:.2f}", (x, 2.78, 2.45), (0.065, 0.11, 3.42), aluminum, 0.008))
for z in [0.78, 2.45, 4.12]:
    add(cube(f"window_transom_{z:.2f}", (0.2, 2.78, z), (4.68, 0.11, 0.075), aluminum, 0.01))
add(cube("window_sill_ash", (0.2, 2.66, 0.72), (4.76, 0.34, 0.08), trim_oak, 0.02))

# Minimalist floating shelf & modern diptych on left gallery wall
add(cube("gallery_shelf", (-3.22, 0.85, 1.62), (0.34, 2.1, 0.06), trim_oak, 0.015))
add(cube("modern_frame_1", (-3.36, 0.35, 2.85), (0.07, 0.95, 1.25), aluminum, 0.015))
add(cube("modern_canvas_1", (-3.31, 0.35, 2.85), (0.03, 0.84, 1.14), art_canvas, 0.005))
add(cube("modern_frame_2", (-3.36, 1.50, 2.85), (0.07, 0.95, 1.25), aluminum, 0.015))
add(cube("modern_canvas_2", (-3.31, 1.50, 2.85), (0.03, 0.84, 1.14), cove_light, 0.005))

bpy.ops.object.select_all(action="DESELECT")
for o in shell.objects:
    o.select_set(True)
bpy.context.view_layer.objects.active = next(iter(shell.objects))
target = OUT / "room-modern-loft.glb"
bpy.ops.export_scene.gltf(filepath=str(target), export_format="GLB", use_selection=True, export_apply=True)
print("EXPORTED_MODERN_LOFT", target, target.stat().st_size)
