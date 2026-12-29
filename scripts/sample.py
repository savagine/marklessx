# Draws the example photo of the website, with invented data. Needs numpy, pillow and piexif:
#   python3 scripts/sample.py internal/webui/static/sample.jpg
import sys, numpy as np, piexif
from PIL import Image, ImageFilter
W,H=1200,800; r=np.random.default_rng(7)
y,x=np.mgrid[0:H,0:W].astype(float)
sky=18+70*(y/H)**1.5
img=sky+130*np.exp(-(((x-860)**2+(y-210)**2)/(2*150**2)))*.5
img[((x-860)**2+(y-210)**2)<52**2]=236
stars=r.random((H,W))>.99955; img=np.where(stars&(y<430),np.maximum(img,170),img)
def ridge(base,amp,seed,rough):
    q=np.random.default_rng(seed); out=np.zeros(W)
    for k in range(1,9): out+=np.sin(np.arange(W)/W*2*np.pi*k*q.uniform(.6,1.5)+q.uniform(0,6.28))*amp/k**rough
    return base+out
for base,amp,seed,tone,rough in ((430,120,3,84,1.05),(520,95,11,58,1.0),(610,70,5,36,1.0),(700,46,23,18,.9)):
    h=ridge(base,amp,seed,rough); m=y>h
    shade=tone+26*np.exp(-(y-h)/40)*np.clip(.55-np.gradient(h)*.7,.1,1)
    haze=(y-h)/220*18
    img=np.where(m,np.clip(shade+haze,0,255),img)
lake=y>712; img=np.where(lake,22+.35*img[::-1][(np.clip(1424-y,0,H-1)).astype(int)*0+ (H-1-np.clip(1424-y,0,H-1)).astype(int),x.astype(int)]+6*np.sin(y*1.1+3*np.sin(x/90)),img)
img+=r.normal(0,3.2,(H,W))
im=Image.fromarray(np.clip(img,0,255).astype('uint8')).filter(ImageFilter.GaussianBlur(.7)).convert('RGB')
T,E,G=piexif.ImageIFD,piexif.ExifIFD,piexif.GPSIFD
ex=piexif.dump({'0th':{T.Make:b'Aurora',T.Model:b'Aurora X100',T.Software:b'Aurora Studio 4.2',T.Artist:b'Alex Example'},'Exif':{E.BodySerialNumber:b'AX-0042-7719',E.DateTimeOriginal:b'2026:11:14 22:47:09',E.LensModel:b'Aurora 24mm f/1.8'},'GPS':{G.GPSLatitudeRef:b'N',G.GPSLatitude:((43,1),(12,1),(10,1)),G.GPSLongitudeRef:b'W',G.GPSLongitude:((4,1),(49,1),(7,1))}})
xmp=b'<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:e="http://iptc.org/std/Iptc4xmpExt/2008-02-29/" xmlns:p="http://ns.adobe.com/photoshop/1.0/" e:DigitalSourceType="http://cv.iptc.org/newscodes/digitalsourcetype/compositeWithTrainedAlgorithmicMedia" e:AIPromptInformation="add a brighter moon above the ridge"/></rdf:RDF></x:xmpmeta>'
im.save(sys.argv[1],quality=74,optimize=True,progressive=True,exif=ex,xmp=xmp)

