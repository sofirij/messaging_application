import { createObject, verifyObject, uploadFile } from "@/lib/api/client/object"

export async function uploadObject(file: File, purpose: string): Promise<number> {
    const upload = await createObject({filename: file.name, declared_size: file.size, declared_type: file.type, purpose: purpose})
    await uploadFile(upload.presigned_url, upload.form_data, file)
    await verifyObject(upload.object_id)
    return upload.object_id
}