"use client"
import { ObjectUploadRequest, ObjectUploadResponse } from "@/types/http/object"
import { fetchWithRetry } from "@/lib/api/client/fetch"
import { HTTPError, ErrorDetail } from "@/types/http/error"
import { httpProtocol, serverURL } from "@/config/defaults"

const apiVersion = "/api/v1"
const apiURL = httpProtocol+serverURL+apiVersion+"/objects"

export async function createObject(req: ObjectUploadRequest): Promise<ObjectUploadResponse> {
    const url = apiURL
    const init = {
        method: "POST",
        headers: {
            "Content-Type": "application/json"
        },
        body: JSON.stringify(req)
    }

    const res = await fetchWithRetry(url, init)

    const json = await res.json()
    if (!res.ok) {
        throw new HTTPError(json.error as ErrorDetail)
    }

    return json.data
}

export async function uploadFile(url: string, formData: Record<string, string>, file: File) {
    const form = new FormData()
    for (const [k, v] of Object.entries(formData)) {
        form.append(k, v)
    }
    form.append("file", file)

    const init = {
        method: "POST",
        body: form
    }

    const res = await fetch(url, init)

    const text = await res.text()
    const xml = new DOMParser().parseFromString(text, "application/xml")

    if (!res.ok) {
        const message = xml.querySelector("Message")?.textContent
        const errorDetail: ErrorDetail = {
            message: message ?? "Failed upload",
            code: res.status
        }
        throw new HTTPError(errorDetail)
    }
}

export async function verifyObject(id: number) {
    const url = `${apiURL}/${id}/verify`
    const init = {
        method: "POST"
    }

    const res = await fetchWithRetry(url, init)

    if (!res.ok) {
        const json = await res.json()
        throw new HTTPError(json.error as ErrorDetail)
    }
}