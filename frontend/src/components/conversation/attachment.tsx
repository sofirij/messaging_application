import Image from "next/image"
import { useState } from "react"
import Popup from "@/components/ui/popup"
import { Attachment } from "@/types/http/message"
import { convertForLoader } from "@/lib/utils/image"

type InputProps = {
    attachments: Attachment[]
}

export default function AttachmentList({attachments}: InputProps) {
    const [fullDisplay, setFullDisplay] = useState(false)
    const [displayAttachment, setDisplayAttachment] = useState<Attachment|null>(null)

    function open(attachment: Attachment) {
        setFullDisplay(true)
        setDisplayAttachment(attachment)
    }

    function renderPreview(attachment: Attachment, height: number, width: number) {
        switch (attachment.file_type) {
            case "image/png":
            case "image/jpeg":
                return (
                    <button onClick={() => open(attachment)} className="block overflow-hidden rounded-md">
                        <Image src={convertForLoader({object: attachment.object_id, backup: ""})} alt={attachment.filename} height={height} width={width} className="h-40 w-40 object-cover transition-opacity hover:opacity-90"/>
                    </button>
                )
        }
    }

    function renderFullDisplay(attachment: Attachment, height: number, width: number) {
        switch (attachment.file_type) {
            case "image":
                return <Image src={convertForLoader({object: attachment.object_id, backup: ""})} alt={attachment.filename} height={1080} width={1920} className="max-h-[75dvh] w-full rounded-lg object-contain"/>
            case "audio":
                return <audio controls src={convertForLoader({object: attachment.object_id, backup: ""})} className="w-full"/>
            case "video":
                return <video controls src={convertForLoader({object: attachment.object_id, backup: ""})} height={height} width={width} className="max-h-[75dvh] w-full rounded-lg bg-black"/>
            case "application":
                return <iframe src={convertForLoader({object: attachment.object_id, backup: ""})} height={height} width={width} className="h-[75dvh] w-full rounded-lg border border-gray-200"></iframe>
        }
    }

    if (attachments.length === 0) return null

    return (
        <div className="flex flex-wrap gap-1.5">
            {attachments.map(attachment => (
                <div key={attachment.object_id}>
                    {renderPreview(attachment, 160, 160)}
                </div>
            ))}
            <Popup popup={fullDisplay} setPopup={setFullDisplay} wide>
                {displayAttachment && (
                    <p className="truncate pr-10 text-sm font-medium text-gray-700">{displayAttachment.filename}</p>
                )}
                {displayAttachment ? renderFullDisplay(displayAttachment, 500, 700) : null}
            </Popup>
        </div>
    )
}
