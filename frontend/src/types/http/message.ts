export type Message = {
    id: number
    conversation_id: number
    sender_id: number
    reply: ReplyMetadata | null
    body: string | null
    deleted: boolean
    created_at: string
    attachments: Attachment[]
}

export type Attachment =  {
    object_id: number
    file_type: string
    file_size: number
    filename: string
}

export type ReplyMetadata = {
    id: number
    sender_id: number
    body: string | null
    deleted: boolean
}

export type PaginatedMessage = {
    messages: Message[]
    next_cursor: number | null
    previous_cursor: number | null
}

export type MessageCreateRequest = {
    reply_to_id: number | null
    body: string | null
    attachments: number[]
}

export type MessageEditRequest = {
    body: string
}