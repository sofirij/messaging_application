import { httpProtocol, serverURL } from "@/config/defaults"

const url = httpProtocol+serverURL+"/uploads"

type ImageProps = {
    src: string
}

export default function ImageLoader({ src }: ImageProps) {
    return `${url}/${src}`
}