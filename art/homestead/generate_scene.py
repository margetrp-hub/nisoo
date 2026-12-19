import bpy, math, os
from mathutils import Vector
from pathlib import Path
ROOT = Path(__file__).resolve().parent
OUT = ROOT.parents[1] / 'go/webui/public/models/homestead'
bpy.context.preferences.filepaths.save_version = 0
OUT.mkdir(exist_ok=True)
bpy.ops.object.select_all(action='SELECT'); bpy.ops.object.delete(use_global=False)
for c in list(bpy.data.collections):
    if c.name != 'Collection': bpy.data.collections.remove(c)

def mat(name, color, rough=0.78, metallic=0.0):
    m=bpy.data.materials.new(name); m.diffuse_color=(*color,1); m.use_nodes=True
    p=m.node_tree.nodes.get('Principled BSDF'); p.inputs['Base Color'].default_value=(*color,1); p.inputs['Roughness'].default_value=rough; p.inputs['Metallic'].default_value=metallic
    return m
wood=mat('Warm oak · satin wood',(0.37,.19,.085)); wood2=mat('Honey oak',(0.56,.34,.16)); cream=mat('Linen · oat',(0.78,.68,.53)); ivory=mat('Cotton · warm ivory',(.91,.85,.72)); sage=mat('Sage velvet',(.27,.39,.31)); deep=mat('Ink blue fabric',(.09,.17,.27)); wall=mat('Limewash · warm ivory',(.77,.72,.62)); floor=mat('Oak parquet',(.35,.22,.13)); rugmat=mat('Woven rug · moss',(.38,.48,.39)); glass=mat('Window · twilight',(.12,.25,.39),.32); brass=mat('Brushed brass',(.56,.37,.16),.28,.62); leaf=mat('Olive leaf',(.18,.34,.19)); terracotta=mat('Terracotta',(.48,.24,.15)); paper=mat('Paper',(.91,.82,.62))

def cube(name, loc, scale, material, bevel=.04):
    bpy.ops.mesh.primitive_cube_add(size=1, location=loc); o=bpy.context.object; o.name=name; o.dimensions=scale; bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    if material:o.data.materials.append(material)
    if bevel:
        mod=o.modifiers.new('Soft crafted edges','BEVEL'); mod.width=bevel; mod.segments=3; bpy.context.view_layer.objects.active=o; bpy.ops.object.modifier_apply(modifier=mod.name)
        o.modifiers.new('Corner normals','WEIGHTED_NORMAL')
    return o

def cyl(name, loc, radius, depth, material, vertices=20):
    bpy.ops.mesh.primitive_cylinder_add(vertices=vertices, radius=radius, depth=depth, location=loc); o=bpy.context.object; o.name=name
    if material:o.data.materials.append(material)
    bevel=o.modifiers.new('Soft edges','BEVEL'); bevel.width=.025; bevel.segments=2; bpy.context.view_layer.objects.active=o; bpy.ops.object.modifier_apply(modifier=bevel.name); o.modifiers.new('Corner normals','WEIGHTED_NORMAL'); return o

def sphere(name, loc, scale, material):
    bpy.ops.mesh.primitive_uv_sphere_add(segments=20, ring_count=12, location=loc); o=bpy.context.object; o.name=name; o.scale=scale; bpy.ops.object.transform_apply(location=False, rotation=False, scale=True); o.data.materials.append(material); bpy.ops.object.shade_smooth(); return o

def group(item_id, make, pos):
    bpy.ops.object.empty_add(type='PLAIN_AXES', location=(0,0,0)); root=bpy.context.object; root.name=item_id; root.empty_display_size=.18
    before=set(bpy.data.objects); make(); made=[o for o in bpy.data.objects if o not in before]
    for o in made:
        matrix=o.matrix_world.copy(); o.parent=root; o.matrix_world=matrix
    root.location=pos
    return root

# A real open-fronted room shell. No drawn/vector room geometry.
shell=bpy.data.collections.new('ROOM · shell'); bpy.context.scene.collection.children.link(shell)
objs=[]
def add(o, coll=shell):
    for c in list(o.users_collection):c.objects.unlink(o)
    coll.objects.link(o); return o
add(cube('oak floor',(0,0,-.13),(7.2,6.2,.26),floor,.06))
add(cube('rear limewash wall',(0,3,2.3),(7.2,.20,4.6),wall,.04))
add(cube('left return wall',(-3.5,1.05,2.3),(.2,4.1,4.6),wall,.04))
# Open right edge: remove the wall that occluded the room from the visitor camera.
add(cube('rear oak skirting',(0,2.84,.12),(7,.12,.24),wood2,.025))
add(cube('left oak skirting',(-3.36,.96,.12),(.12,3.82,.24),wood2,.025))
# Exposed edges, floor boards and a small gallery on the side wall.
add(cube('oak cap', (0,3,4.61),(7.24,.23,.08), wood2,.018))
add(cube('oak cap', (-3.5,1,4.61),(.23,4.12,.08), wood2,.018))
add(cube('oak end', (-3.5,-1.01,2.3),(.22,.08,4.6), wood2,.018))
for k in range(1,12):
    add(cube('parquet seam',(0,-3.1+k*6.2/12,.001),(7.1,.012,.003),wood,.001))
for i,col in enumerate([sage,terracotta]):
    y=.16+i*1.24
    add(cube('print frame',(-3.36,y,2.62),(.1,1.02,1.34),wood,.024))
    add(cube('print mat',(-3.30,y,2.62),(.035,.93,1.24),ivory,.01))
    add(cube('print',(-3.27,y,2.62),(.03,.75,1.06),col,.01))
    add(sphere('print sun',(-3.244,y-.1,2.84),(.01,.14,.14),paper))
    for a in [-.14,.15]:add(sphere('print hills',(-3.235+a*.03,y+a,2.28),(.012,.22,.18+a*.6),leaf if a>0 else cream))
# Large mullioned window centered on the rear wall
add(cube('window twilight glass',(-.2,2.83,2.75),(3.25,.07,2.15),glass,.025))
for x in [-1.84,-.2,1.44]: add(cube('window oak mullion',(x,2.76,2.75),(.075,.12,2.22),cream,.012))
for z in [1.68,3.82]: add(cube('window oak frame',(-.2,2.76,z),(3.34,.12,.09),wood2,.02))
add(cube('window ledge',(-.2,2.62,1.62),(3.6,.44,.10),wood2,.03))
add(sphere('moon',(.78,2.758,3.28),(.24,.018,.24),paper))
for i in range(12):
    add(sphere('star',(-1.68+i*.24,2.766,2.82+((i*17)%11)*.078),(.022,.01,.022),ivory))
for i in range(12):
    h=.36+((i*7)%9)*.075
    x=-1.67+i*.265
    add(cube('city dusk',(x,2.73,1.7+h/2),(.25,.025,h),deep,.008))
    for j in range(1, int(h/.15)):
        add(cube('city light',(x+(.044 if j%2 else -.044),2.707,1.7+j*.15),(.058,.015,.065),paper,.003))

# Furniture library groups exported separately; positions default to authored layout.
def desk():
    cube('desk top',(0,0,1.22),(1.65,.78,.12),wood2,.07)
    for x in [-.68,.68]:
        cube('desk leg',(x,0,.65),(.10,.64,1.12),wood,.035)
        cube('drawer face',(x*.55,-.395,1.00),(.54,.025,.31),wood,.025)
        sphere('drawer knob',(x*.55,-.42,1.00),(.035,.02,.035),brass)
    cube('closed book',(-.35,-.1,1.34),(.34,.24,.08),terracotta,.025)
    cube('book pages',(-.35,-.1,1.39),(.30,.22,.025),ivory,.01)
    cyl('desk lamp base',(.53,.06,1.32),.14,.06,brass)
    cyl('desk lamp stem',(.53,.06,1.56),.023,.46,brass)
    bpy.ops.mesh.primitive_cone_add(vertices=24,radius1=.245,radius2=.145,depth=.31,location=(.53,.06,1.82));bpy.context.object.data.materials.append(cream)
    before=set(bpy.data.objects);chair()
    for o in set(bpy.data.objects)-before:o.location.y=-.82-o.location.y
def creator_rig():
    cube('studio top',(0,0,1.22),(1.92,.86,.12),wood,.05)
    for x in [-.78,.78]:
        cube('studio leg',(x,0,.59),(.12,.66,1.18),deep,.03)
    for x in [-.44,.44]:
        cube('display base',(x,.14,1.31),(.32,.19,.05),deep,.02)
        cube('display stem',(x,.14,1.47),(.08,.07,.32),deep,.02)
        cube('display',(x,.14,1.77),(.86,.08,.56),deep,.04)
        cube('screen',(x,.09,1.77),(.79,.025,.49),sage if x<0 else glass,.012)
        for i,w in enumerate([.28,.39,.18]):
            cube('timeline',(x-.3+w/2,.071,1.89-i*.072),(w,.012,.026),ivory if i!=1 else cream,.005)
    cube('drawing tablet',(.39,-.19,1.31),(.51,.32,.035),deep,.015)
    cube('stylus',(.43,-.19,1.34),(.31,.023,.02),ivory,.008).rotation_euler.z=.32
    cube('keyboard',(-.31,-.16,1.31),(.65,.24,.05),cream,.02)
    for i in range(3):
        cube('key row',(-.31,-.23+i*.07,1.34),(.60,.045,.018),ivory,.007)
    cyl('stool',(-.14,-.78,.77),.32,.16,deep)
    cyl('stem',(-.14,-.78,.37),.06,.73,brass)
    cyl('foot',(-.14,-.78,.04),.27,.08,deep)

def sofa():
    cube('sofa plinth',(0,0,.30),(1.95,.80,.38),wood,.12)
    cube('sofa seat',(0,-.02,.57),(1.94,.85,.28),sage,.14)
    cube('sofa back',(0,.31,.94),(1.94,.24,.95),sage,.14)
    for x in [-.92,.92]:cube('rolled sofa arm',(x,-.04,.73),(.24,.83,.62),sage,.12)
    for x in [-.48,.48]:cube('loose cushion',(x,-.18,.78),(.72,.13,.48),cream,.10)
    for x in [-.65,.65]:cube('sofa foot',(x,.15,.11),(.11,.12,.23),wood2,.025)
def table():
    cyl('round table top',(0,0,.75),.57,.12,wood2,48)
    cyl('table pedestal',(0,0,.40),.10,.64,wood,24)
    for a in [0,2.1,4.2]:
        o=cube('tripod foot',(math.cos(a)*.29,math.sin(a)*.29,.12),(.08,.08,.32),wood,.025);o.rotation_euler[1]=math.cos(a)*.18;o.rotation_euler[0]=math.sin(a)*.18
def chair():
    cube('chair seat',(0,0,.55),(.54,.53,.14),wood2,.055)
    cube('chair back',(0,.23,.92),(.52,.10,.78),sage,.055)
    for x in [-.21,.21]:
        for y in [-.20,.20]:cube('chair leg',(x,y,.27),(.055,.055,.50),wood,.018)
def fireplace():
    cube('stone fireplace',(0,0,.72),(1.55,.48,1.42),cream,.07)
    cube('hearth opening',(0,-.25,.66),(.92,.035,.72),deep,.035)
    sphere('amber flame',(0,-.29,.59),(.23,.035,.32),terracotta)
    cube('oak mantel',(0,-.05,1.48),(1.72,.58,.14),wood2,.045)
def light():
    cyl('lamp foot',(0,0,.08),.27,.12,brass,32);cyl('lamp stem',(0,0,1.0),.035,1.8,brass,16);sphere('lamp shade',(0,0,1.92),(.34,.34,.27),cream)
def fairy():
    # Curved drape with warm bulb beads
    cu=bpy.data.curves.new('gentle fairy-light cable','CURVE');cu.dimensions='3D';cu.bevel_depth=.012;cu.bevel_resolution=3;sp=cu.splines.new('BEZIER');sp.bezier_points.add(4)
    for i,p in enumerate(sp.bezier_points):p.co=(-1.35+i*.675,0,3.77+abs(i-2)*.18);p.handle_left_type='AUTO';p.handle_right_type='AUTO'
    cable=bpy.data.objects.new('cable',cu);bpy.context.collection.objects.link(cable);cable.data.materials.append(brass)
    for i in range(7):sphere('warm bulb',(-1.2+i*.4,-.025,3.69+abs(i-3)*.10),(.075,.075,.075),paper)
def bookshelf():
    cube('bookcase back',(0,0,1.03),(1.12,.14,2.05),wood,.05)
    for x in [-.52,.52]:cube('bookcase upright',(x,-.11,1.03),(.10,.32,2.10),wood2,.025)
    for z in [.18,.76,1.34,1.92]:cube('bookcase shelf',(0,-.12,z),(1.12,.38,.075),wood2,.02)
    for x,col in [(-.34,terracotta),(-.17,deep),(0,leaf),(.17,cream),(.34,wood2)]:cube('hardback book',(x,-.19,.50),(.13,.22,.48),col,.012)
def plant():
    cyl('ceramic planter',(0,0,.28),.25,.48,terracotta,32);cyl('soil',(0,0,.53),.22,.035,wood,32)
    for i,a in enumerate([0,.9,1.9,2.8,3.7,4.7,5.6]):
        x=math.cos(a)*.25; y=math.sin(a)*.18
        o=sphere('olive leaf',(x,y,.95+(i%3)*.09),(.13,.09,.35),leaf if i%2 else sage);o.rotation_euler[1]=math.cos(a)*.48;o.rotation_euler[0]=math.sin(a)*.38
        cyl('branch',(x*.45,y*.45,.73),.018,.48,wood2,8)
def polaroid():
    cube('oak photo rail',(0,0,1.9),(1.75,.09,.11),wood2,.025)
    for i,col in enumerate([cream,paper,ivory]):
        x=-.48+i*.48
        cube('photo frame',(x,-.08,1.45),(.39,.055,.54),ivory,.015)
        cube('photo image',(x,-.115,1.51),(.31,.025,.32),sage if i==0 else (glass if i==1 else terracotta),.005)
        cube('photo caption',(x,-.116,1.30),(.22,.012,.025),wood2,.002)
def cat():
    cube('soft sleeping cat body',(0,0,.30),(.84,.40,.34),cream,.16)
    sphere('cat shoulder',(-.28,-.02,.40),(.30,.25,.29),cream)
    sphere('cat head',(-.48,-.02,.50),(.24,.23,.23),cream)
    for x in [-.62,-.34]:
        bpy.ops.mesh.primitive_cone_add(vertices=20,radius1=.105,radius2=.012,depth=.23,location=(x,-.02,.70));bpy.context.object.name='cat ear';bpy.context.object.data.materials.append(terracotta)
    for x in [-.56,-.40]:sphere('cat closed eye',(x,-.236,.53),(.027,.012,.014),wood)
    sphere('cat nose',(-.48,-.248,.47),(.035,.018,.024),terracotta)
    cu=bpy.data.curves.new('curled cat tail','CURVE');cu.dimensions='3D';cu.bevel_depth=.055;cu.bevel_resolution=4;sp=cu.splines.new('BEZIER');sp.bezier_points.add(3)
    for i,b in enumerate(sp.bezier_points):b.co=(.31+i*.12,0,.40+(.2 if i in [1,2] else 0));b.handle_left_type='AUTO';b.handle_right_type='AUTO'
    ob=bpy.data.objects.new('curled cat tail',cu);bpy.context.collection.objects.link(ob);cu.materials.append(cream)
def rug():
    cube('woven rug',(0,0,.025),(2.65,1.85,.045),rugmat,.18)
    for i in range(9):cube('rug stitch',(0,-.73+i*.18,.05),(2.24,.012,.012),cream,.003)
def bed():
    cube('bed frame',(0,0,.38),(1.75,2.3,.45),wood,.10);cube('mattress',(0,-.04,.68),(1.78,2.24,.25),cream,.14);cube('duvet',(0,-.25,.84),(1.72,1.45,.16),sage,.13)
    for x in [-.48,.48]:cube('pillow',(x,.72,.84),(.70,.42,.18),ivory,.08)
    cube('headboard',(0,1.12,.88),(1.92,.13,1.12),wood2,.07)
# each root is an individually addressable 3D workshop item
item_collection=bpy.data.collections.new('WORKSHOP · 3D ITEMS');bpy.context.scene.collection.children.link(item_collection)
items=[('furn_wood_desk',desk,(-1.9,1.0,0)),('furn_cozy_sofa',sofa,(0,-1.5,0)),('furn_tea_tatami',table,(0,-.3,0)),('furn_creator_rig',creator_rig,(2.0,1.0,0)),('furn_fireplace',fireplace,(-2.0,1.9,0)),('furn_floor_lamp',light,(2.3,-.9,0)),('decor_fairy_lights',fairy,(0,2.3,0)),('decor_vinyl_shelf',bookshelf,(2.6,1.7,0)),('decor_sleepy_cat',cat,(-2.6,-1.7,0)),('furn_loom_rug',rug,(-.5,-1.5,0)),('furn_bed',bed,(2.0,1.0,0)),('decor_potted_olive',plant,(-2.5,-1.6,0)),('decor_polaroid_wall',polaroid,(0,2.7,0))]
roots=[]
for item_id,fn,pos in items:
    before=set(bpy.data.objects);root=group(item_id,fn,pos);roots.append(root)
    for o in [x for x in bpy.data.objects if x not in before and x!=root]:
        for c in list(o.users_collection):c.objects.unlink(o)
        item_collection.objects.link(o)
    for c in list(root.users_collection):c.objects.unlink(root)
    item_collection.objects.link(root)

# Match the starter layout. Keep the rest of the library out of the render.
layout={'furn_bed':(2,1.38,0),'furn_wood_desk':(-1.65,1.82,0),'furn_loom_rug':(-.32,-.82,0),'decor_potted_olive':(-2.76,-.48,0),'decor_fairy_lights':(-.2,2.48,0)}
for root in roots:
    if root.name in layout:root.location=layout[root.name]
    else:
        for o in root.children:o.hide_render=True
# Render one actual Blender preview for art review
scene=bpy.context.scene
world=bpy.data.worlds.new('Dusk ambience') if not bpy.data.worlds else bpy.data.worlds[0];scene.world=world;world.use_nodes=True;world.node_tree.nodes['Background'].inputs['Color'].default_value=(.18,.23,.32,1);world.node_tree.nodes['Background'].inputs['Strength'].default_value=.32
ld=bpy.data.lights.new('large softbox','AREA');lo=bpy.data.objects.new('large softbox',ld);scene.collection.objects.link(lo);lo.location=(-3,-4,7);ld.energy=850;ld.size=6
ld2=bpy.data.lights.new('window spill','AREA');lo2=bpy.data.objects.new('window spill',ld2);scene.collection.objects.link(lo2);lo2.location=(0,2.4,3);lo2.rotation_euler=(math.radians(25),0,math.pi);ld2.energy=350;ld2.size=3
camd=bpy.data.cameras.new('room camera');cam=bpy.data.objects.new('room camera',camd);scene.collection.objects.link(cam);cam.location=(8,-11,8);target=Vector((0,0,2.1));cam.rotation_euler=(target-Vector(cam.location)).to_track_quat('-Z','Y').to_euler();camd.type='ORTHO';camd.ortho_scale=11.75;scene.camera=cam
scene.render.engine='BLENDER_EEVEE';scene.eevee.taa_render_samples=48;scene.render.resolution_x=1200;scene.render.resolution_y=900;scene.render.resolution_percentage=70;scene.render.image_settings.file_format='PNG';scene.render.filepath=str(ROOT/'aqi-room-preview.png');scene.view_settings.view_transform='AgX'
bpy.ops.render.render(write_still=True)
# Export shell separately
for o in bpy.context.selected_objects:o.select_set(False)
for o in shell.objects:o.select_set(True)
bpy.context.view_layer.objects.active=next(iter(shell.objects));bpy.ops.export_scene.gltf(filepath=str(OUT/'room-shell.glb'),export_format='GLB',use_selection=True,export_apply=True)
# Export each workshop model as a real, independently placeable glTF binary
for root in roots:
    authored=root.location.copy();root.location=(0,0,0);bpy.context.view_layer.update()
    bpy.ops.object.select_all(action='DESELECT');root.select_set(True)
    for child in root.children:child.select_set(True)
    bpy.context.view_layer.objects.active=root
    bpy.ops.export_scene.gltf(filepath=str(OUT/(root.name+'.glb')),export_format='GLB',use_selection=True,export_apply=True)
    root.location=authored
# Save editable native Blender source
bpy.ops.wm.save_as_mainfile(filepath=str(ROOT/'aqi-homestead.blend'))
print('EXPORTS',len(list(OUT.glob('*.glb'))),'BLEND',ROOT/'aqi-homestead.blend')
