import bpy
import os
from mathutils import Vector

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), '..', '..'))
MODEL_DIR = os.path.join(ROOT, 'go', 'webui', 'public', 'models', 'homestead')
OUT_DIR = os.path.join(MODEL_DIR, 'thumbs')
ITEMS = sorted(
    os.path.splitext(f)[0]
    for f in os.listdir(MODEL_DIR)
    if f.endswith('.glb') and f.startswith(('decor_', 'furn_'))
)

# Item-specific ideal 3/4 miniature camera viewing directions so fronts & details read unmistakably
CAM_DIRECTIONS = {
    'furn_fireplace': Vector((0.55, -1.65, 0.58)),
    'furn_cozy_sofa': Vector((0.95, -1.60, 0.72)),
    'furn_wood_desk': Vector((1.05, -1.55, 0.85)),
    'furn_creator_rig': Vector((0.90, -1.60, 0.78)),
    'furn_tea_tatami': Vector((1.05, -1.45, 1.05)),
    'furn_tea_table': Vector((1.05, -1.50, 0.90)),
    'furn_floor_lamp': Vector((0.80, -1.65, 0.42)),
    'furn_bed': Vector((1.15, -1.45, 0.95)),
    'furn_loom_rug': Vector((0.95, -1.35, 1.25)),
    'decor_sleepy_cat': Vector((0.75, -1.65, 0.82)),
    'decor_potted_olive': Vector((0.85, -1.55, 0.55)),
    'decor_vinyl_shelf': Vector((0.75, -1.65, 0.62)),
    'decor_polaroid_wall': Vector((0.35, -1.75, 0.25)),
    'decor_fairy_lights': Vector((0.28, -1.80, 0.22)),
}


def clear_scene():
    bpy.ops.object.select_all(action='SELECT')
    bpy.ops.object.delete(use_global=False)
    for datablocks in (bpy.data.meshes, bpy.data.curves, bpy.data.materials, bpy.data.cameras, bpy.data.lights):
        for block in list(datablocks):
            if block.users == 0:
                datablocks.remove(block)


def look_at(obj, target):
    obj.rotation_euler = (Vector(target) - obj.location).to_track_quat('-Z', 'Y').to_euler()


def render_one(item):
    clear_scene()
    source = os.path.join(MODEL_DIR, item + '.glb')
    bpy.ops.import_scene.gltf(filepath=source)
    meshes = [o for o in bpy.context.scene.objects if o.type == 'MESH']
    if not meshes:
        raise RuntimeError('no mesh in ' + source)

    corners = []
    for obj in meshes:
        for corner in obj.bound_box:
            corners.append(obj.matrix_world @ Vector(corner))
    low = Vector((min(v.x for v in corners), min(v.y for v in corners), min(v.z for v in corners)))
    high = Vector((max(v.x for v in corners), max(v.y for v in corners), max(v.z for v in corners)))
    center = (low + high) * 0.5
    extent = max(high.x - low.x, high.y - low.y, high.z - low.z, 0.01)

    # Invisible shadow catcher plane directly beneath the object for soft grounded contact AO!
    if item not in ('decor_fairy_lights', 'decor_polaroid_wall'):
        bpy.ops.mesh.primitive_plane_add(size=max(extent * 6.0, 8.0), location=(center.x, center.y, low.z - 0.002))
        catcher = bpy.context.object
        catcher.name = 'ShadowCatcher'
        catcher.is_shadow_catcher = True

    # Warm soft studio ambient environment
    world = bpy.context.scene.world
    world.use_nodes = True
    world.node_tree.nodes['Background'].inputs['Color'].default_value = (0.98, 0.94, 0.87, 1.0)
    world.node_tree.nodes['Background'].inputs['Strength'].default_value = 0.42

    # 3/4 Miniature Studio Orthographic Camera framed cleanly (82% fill)
    cam_data = bpy.data.cameras.new('Catalog Camera')
    cam = bpy.data.objects.new('Catalog Camera', cam_data)
    bpy.context.collection.objects.link(cam)
    direction = CAM_DIRECTIONS.get(item, Vector((1.05, -1.55, 0.82))).normalized()
    distance = max(extent * 3.8, 3.5)
    cam.location = center + direction * distance
    look_at(cam, center)
    cam_data.type = 'ORTHO'
    rotation = cam.rotation_euler.to_matrix()
    view = rotation.transposed()
    points = [view @ (obj.matrix_world @ v.co - center) for obj in meshes for v in obj.data.vertices]
    left, right = min(v.x for v in points), max(v.x for v in points)
    bottom, top = min(v.y for v in points), max(v.y for v in points)
    cam.location += rotation @ Vector(((left + right) / 2, (bottom + top) / 2 - (top - bottom) * 0.025, 0))
    cam_data.ortho_scale = max(right - left, (top - bottom) * 4.0 / 3.0) / 0.80
    bpy.context.scene.camera = cam

    # 3-Point Warm Studio Lighting: overhead soft WarmKey casts grounded contact shadow; Fill/Rim shadowless to prevent border clipping
    lights = [
        ('WarmKey', (2.2, -1.8, 7.6), 680.0, 4.2, (1.0, 0.93, 0.82), True),
        ('SoftFill', (-4.2, -1.8, 3.6), 250.0, 4.6, (0.96, 0.97, 1.0), False),
        ('CoolRim', (1.2, 4.5, 4.8), 440.0, 3.0, (0.84, 0.92, 1.0), False),
    ]
    for name, loc, energy, size, col, cast_shadow in lights:
        data = bpy.data.lights.new(name, type='AREA')
        data.energy = energy
        data.shape = 'DISK'
        data.size = size
        data.color = col
        data.use_shadow = cast_shadow
        light = bpy.data.objects.new(name, data)
        bpy.context.collection.objects.link(light)
        light.location = center + Vector(loc)
        look_at(light, center)

    # Render with Blender 5.3 Cycles + OpenImageDenoise at crisp 640x480 RGBA WebP!
    scene = bpy.context.scene
    scene.render.engine = 'CYCLES'
    scene.cycles.device = 'CPU'
    scene.cycles.samples = 40
    scene.cycles.use_adaptive_sampling = True
    scene.cycles.use_denoising = True
    scene.cycles.max_bounces = 6
    scene.cycles.diffuse_bounces = 3
    scene.cycles.glossy_bounces = 3
    scene.render.resolution_x = 640
    scene.render.resolution_y = 480
    scene.render.resolution_percentage = 100
    scene.render.image_settings.file_format = 'WEBP'
    scene.render.image_settings.quality = 90
    scene.render.image_settings.color_mode = 'RGBA'
    scene.render.film_transparent = True
    scene.render.filepath = os.path.join(OUT_DIR, item + '.webp')
    scene.render.image_settings.color_depth = '8'
    scene.view_settings.view_transform = 'AgX'
    scene.view_settings.look = 'AgX - Medium High Contrast'
    scene.view_settings.exposure = 0.15
    bpy.ops.render.render(write_still=True)


os.makedirs(OUT_DIR, exist_ok=True)
for item in ITEMS:
    render_one(item)
    print('RENDERED_CYCLES', item, flush=True)
