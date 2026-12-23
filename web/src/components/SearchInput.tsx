import { InputGroup } from "@heroui/react";
import { Icon } from "./Icon";

interface Props {
  placeholder: string;
  title?: string;
}

// HeroUI 会将带前缀输入框的起始内边距归零. 分割线后的留白和镜圈的视觉对齐由所有搜索框共享.
export function SearchInput({ placeholder, title }: Props) {
  return (
    <InputGroup fullWidth className="min-h-10">
      <InputGroup.Prefix className="h-auto w-10 shrink-0 self-stretch px-0 text-muted *:translate-px">
        <Icon name="search" />
      </InputGroup.Prefix>
      <InputGroup.Input className="search-input ps-3 placeholder:text-sm" type="search" placeholder={placeholder}
        title={title} autoComplete="off" spellCheck={false} />
    </InputGroup>
  );
}
