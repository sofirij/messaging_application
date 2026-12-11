import { httpProtocol, serverURL } from "@/config/defaults";
import { ImageProps } from "@/types/image";

const backupURL = httpProtocol+serverURL+"/uploads"
const objectURL = httpProtocol+serverURL+"/api/v1"+"/objects"

export function convertForLoader({object, backup}: ImageProps): string {
    if (!object) {
        return  `${backupURL}/${backup}`
    }

    return  `${objectURL}/${object}`
}