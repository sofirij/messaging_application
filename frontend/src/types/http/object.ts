export type ObjectUploadResponse = {
    object_id: number
    presigned_url: string
    form_data: Record<string, string>
}

export type ObjectUploadRequest = {
    filename: string
    declared_type: string
    declared_size: number
    purpose: string
}