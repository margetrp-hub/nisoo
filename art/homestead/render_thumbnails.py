import bpy
import os
from mathutils import Vector

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), '..', '..'))
MODEL_DIR = os.path.join(ROOT, 'go', 'webui', 'public', 'models', 'homestead')
OUT_DIR = os.path.join(MODEL_DIR, 'thumbs')
ITEMS = sorted(os.path.splitext(f)[0] for f in os.listdir(MODEL_DIR)
               if f.endswith('.glb') and f.startswith(('decor_', 'furn_')))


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

    # Keep the catalog image focused on the object, independent of the scene's room scale.
    corners = []
    for obj in meshes:
        for corner in obj.bound_box:
            corners.append(obj.matrix_world @ Vector(corner))
    low = Vector((min(v.x for v in corners), min(v.y for v in corners), min(v.z for v in corners)))
    high = Vector((max(v.x for v in corners), max(v.y for v in corners), max(v.z for v in corners)))
    center = (low + high) * 0.5
    extent = max(high.x - low.x, high.y - low.y, high.z - low.z, 0.01)
    # A room-like warm miniature look, with no floor plane so cards remain clean.
    world = bpy.context.scene.world
    world.use_nodes = True
    world.node_tree.nodes['Background'].inputs['Color'].default_value = (0.93, 0.89, 0.78, 1.0)
    world.node_tree.nodes['Background'].inputs['Strength'].default_value = 0.32

    cam_data = bpy.data.cameras.new('Catalog Camera')
    cam = bpy.data.objects.new('Catalog Camera', cam_data)
    bpy.context.collection.objects.link(cam)
    direction = Vector((1.15, -1.55, 0.95)).normalized()
    distance = max(extent * 3.5, 3.0)
    cam.location = center + direction * distance
    look_at(cam, center)
    cam_data.type = 'ORTHO'
    # Fit the silhouette in camera space, including the portrait pieces.
    rotation = cam.rotation_euler.to_matrix()
    view = rotation.transposed()
    points = [view @ (obj.matrix_world @ v.co - center) for obj in meshes for v in obj.data.vertices]
    left, right = min(v.x for v in points), max(v.x for v in points)
    bottom, top = min(v.y for v in points), max(v.y for v in points)
    cam.location += rotation @ Vector(((left + right) / 2, (bottom + top) / 2, 0))
    cam_data.ortho_scale = max(right - left, (top - bottom) * 4 / 3) / 0.87
    bpy.context.scene.camera = cam

    for name, loc, energy, size in [
        ('Key', (4.0, -4.5, 7.0), 480.0, 4.0),
        ('Fill', (-4.0, -1.5, 3.5), 260.0, 3.0),
        ('Rim', (1.5, 4.0, 5.5), 360.0, 3.0),
    ]:
        data = bpy.data.lights.new(name, type='AREA')
        data.energy = energy
        data.shape = 'DISK'
        data.size = size
        light = bpy.data.objects.new(name, data)
        bpy.context.collection.objects.link(light)
        light.location = center + Vector(loc)
        look_at(light, center)

    scene = bpy.context.scene
    scene.render.engine = 'BLENDER_EEVEE'
    scene.render.resolution_x = 480
    scene.render.resolution_y = 360
    scene.render.resolution_percentage = 100
    scene.render.image_settings.file_format = 'WEBP'
    scene.render.image_settings.quality = 92
    scene.render.image_settings.color_mode = 'RGBA'
    scene.render.film_transparent = True
    scene.render.filepath = os.path.join(OUT_DIR, item + '.webp')
    scene.render.image_settings.color_depth = '8'
    scene.view_settings.look = 'AgX - Medium High Contrast'
    bpy.ops.render.render(write_still=True)


os.makedirs(OUT_DIR, exist_ok=True)
for item in ITEMS:
    render_one(item)
    print('RENDERED', item, flush=True)
