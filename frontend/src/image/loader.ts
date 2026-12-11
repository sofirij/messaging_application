// src is meant for objects
// backup will come from the server filesystem
type ImageProps = {
    src: string
}

export default function ImageLoader({ src }: ImageProps) {
    return src
}